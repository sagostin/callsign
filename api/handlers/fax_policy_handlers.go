package handlers

import (
	"errors"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/fax/policy"

	"github.com/gofiber/fiber/v2"
)

// Fax negotiation policy: rules (the tenant's, plus read-only system-wide
// ones), what's been learned per number, pair states, and a dry run.

type faxRuleInput struct {
	Scope     string     `json:"scope"`
	Src       string     `json:"src"`
	Dst       string     `json:"dst"`
	Effect    string     `json:"effect"`
	Var       string     `json:"var"`
	Value     string     `json:"value"`
	AppliesTo string     `json:"applies_to"`
	Enabled   *bool      `json:"enabled"`
	Note      string     `json:"note"`
	ExpiresAt *time.Time `json:"expires_at"`
	System    bool       `json:"system"` // system admins: a rule for every tenant
}

var faxEffects = map[string]bool{
	models.FaxEffectT38Off: true, models.FaxEffectT38On: true,
	models.FaxEffectECMOff: true, models.FaxEffectECMOn: true,
	models.FaxEffectV17Off: true, models.FaxEffectV17On: true,
	models.FaxEffectSetVar: true,
}

// apply checks the input and copies it onto a rule.
func (in faxRuleInput) apply(r *models.FaxPolicyRule, country models.Country) error {
	r.Scope = strings.TrimSpace(in.Scope)
	r.Src, r.Dst = country.Number(in.Src), country.Number(in.Dst)
	switch r.Scope {
	case models.FaxScopePair:
		if r.Src == "" || r.Dst == "" {
			return errors.New("a pair rule needs both numbers")
		}
	case models.FaxScopeDst:
		if r.Dst == "" {
			return errors.New("enter the fax number the rule is for")
		}
		r.Src = ""
	case models.FaxScopeSrc:
		if r.Src == "" {
			return errors.New("enter the calling number the rule is for")
		}
		r.Dst = ""
	default:
		return errors.New("scope must be pair, dst or src")
	}
	r.Effect = strings.TrimSpace(in.Effect)
	if !faxEffects[r.Effect] {
		return errors.New("unknown effect")
	}
	r.Var, r.Value = "", ""
	if r.Effect == models.FaxEffectSetVar {
		name, value := strings.TrimSpace(in.Var), strings.TrimSpace(in.Value)
		if err := policy.ValidateVar(name, value); err != nil {
			return err
		}
		r.Var, r.Value = name, value
	}
	r.AppliesTo = in.AppliesTo
	switch r.AppliesTo {
	case "":
		r.AppliesTo = models.FaxAppliesBoth
	case models.FaxAppliesBoth, models.FaxAppliesSoftmodem, models.FaxAppliesBridge:
	default:
		return errors.New("applies_to must be both, softmodem or bridge")
	}
	r.Enabled = in.Enabled == nil || *in.Enabled
	if len(in.Note) > 255 {
		return errors.New("the note is too long")
	}
	r.Note = strings.TrimSpace(in.Note)
	r.ExpiresAt = in.ExpiresAt
	// An admin's rule is a manual one, even when it edits a learned rule.
	r.Origin, r.FailureCount = models.FaxOriginManual, 0
	return nil
}

func faxRuleView(r models.FaxPolicyRule, editable bool) fiber.Map {
	return fiber.Map{
		"id": r.ID, "scope": r.Scope, "src": r.Src, "dst": r.Dst, "effect": r.Effect,
		"var": r.Var, "value": r.Value, "applies_to": r.AppliesTo, "origin": r.Origin,
		"failure_count": r.FailureCount, "expires_at": r.ExpiresAt, "enabled": r.Enabled,
		"note": r.Note, "system": r.TenantID == nil, "editable": editable,
		"created_at": r.CreatedAt, "updated_at": r.UpdatedAt,
	}
}

func (fh *FaxHandler) canEditSystemRules(c *fiber.Ctx) bool {
	return middleware.GetRole(c) == models.RoleSystemAdmin
}

// GetFaxPolicy lists the rules, what's been learned and the pair states.
func (fh *FaxHandler) GetFaxPolicy(c *fiber.Ctx) error {
	db := fh.Handler.DB
	tenantID := middleware.GetTenantID(c)
	now := time.Now()
	var rules []models.FaxPolicyRule
	db.Where("(tenant_id = ? OR tenant_id IS NULL)", tenantID).
		Where("(expires_at IS NULL OR expires_at > ?)", now).
		Order("tenant_id IS NULL").
		Order("CASE scope WHEN 'pair' THEN 0 WHEN 'dst' THEN 1 ELSE 2 END").
		Order("origin DESC").Order("id").Find(&rules)
	views := make([]fiber.Map, 0, len(rules))
	system := fh.canEditSystemRules(c)
	for _, r := range rules {
		views = append(views, faxRuleView(r, r.TenantID != nil || system))
	}
	var learning []models.FaxNumberHealth
	db.Where("tenant_id = ?", tenantID).Order("updated_at DESC").Limit(200).Find(&learning)
	var pairs []models.FaxPairState
	db.Where("tenant_id = ?", tenantID).Order("updated_at DESC").Limit(200).Find(&pairs)
	return c.JSON(fiber.Map{"rules": views, "learning": learning, "pairs": pairs,
		"probe_minutes": int(policy.ProbeWindow / time.Minute), "heal_after": policy.HealAfter})
}

// findEditableRule loads a rule the caller may change.
func (fh *FaxHandler) findEditableRule(c *fiber.Ctx) (*models.FaxPolicyRule, error) {
	id, err := strconv.ParseUint(c.Params("id"), 10, 64)
	if err != nil {
		return nil, fiber.NewError(fiber.StatusBadRequest, "Invalid rule ID")
	}
	var r models.FaxPolicyRule
	q := fh.Handler.DB.Where("id = ?", id)
	if fh.canEditSystemRules(c) {
		q = q.Where("(tenant_id = ? OR tenant_id IS NULL)", middleware.GetTenantID(c))
	} else {
		q = q.Where("tenant_id = ?", middleware.GetTenantID(c))
	}
	if err := q.First(&r).Error; err != nil {
		return nil, fiber.NewError(fiber.StatusNotFound, "Rule not found")
	}
	return &r, nil
}

func faxPolicyError(c *fiber.Ctx, err error) error {
	var fe *fiber.Error
	if errors.As(err, &fe) {
		return c.Status(fe.Code).JSON(fiber.Map{"error": fe.Message})
	}
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
}

// CreateFaxPolicyRule adds a manual rule.
func (fh *FaxHandler) CreateFaxPolicyRule(c *fiber.Ctx) error {
	var in faxRuleInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	var r models.FaxPolicyRule
	if err := in.apply(&r, models.TenantCountry(fh.Handler.DB, middleware.GetTenantID(c))); err != nil {
		return faxPolicyError(c, err)
	}
	if in.System {
		if !fh.canEditSystemRules(c) {
			return c.Status(fiber.StatusForbidden).JSON(fiber.Map{"error": "Only a system admin can add a rule for every tenant"})
		}
	} else {
		tid := middleware.GetTenantID(c)
		r.TenantID = &tid
	}
	if err := fh.Handler.DB.Create(&r).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the rule"})
	}
	return c.Status(fiber.StatusCreated).JSON(faxRuleView(r, true))
}

// UpdateFaxPolicyRule changes a rule; a learned rule becomes a manual one.
func (fh *FaxHandler) UpdateFaxPolicyRule(c *fiber.Ctx) error {
	r, err := fh.findEditableRule(c)
	if err != nil {
		return faxPolicyError(c, err)
	}
	var in faxRuleInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	if err := in.apply(r, models.TenantCountry(fh.Handler.DB, middleware.GetTenantID(c))); err != nil {
		return faxPolicyError(c, err)
	}
	if err := fh.Handler.DB.Save(r).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the rule"})
	}
	return c.JSON(faxRuleView(*r, true))
}

// DeleteFaxPolicyRule removes a rule.
func (fh *FaxHandler) DeleteFaxPolicyRule(c *fiber.Ctx) error {
	r, err := fh.findEditableRule(c)
	if err != nil {
		return faxPolicyError(c, err)
	}
	fh.Handler.DB.Delete(r)
	return c.JSON(fiber.Map{"message": "Rule deleted"})
}

// ForgetFaxNumber clears what was learned about a number: its failure
// count and learned rules.
func (fh *FaxHandler) ForgetFaxNumber(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var h models.FaxNumberHealth
	if err := fh.Handler.DB.Where("id = ? AND tenant_id = ?", c.Params("id"), tenantID).First(&h).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Number not found"})
	}
	policy.Forget(fh.Handler.DB, tenantID, h.Number)
	return c.JSON(fiber.Map{"message": "Forgot what was learned about " + h.Number})
}

// ClearFaxPairs clears pair states: one (?id=) or all of the tenant's.
func (fh *FaxHandler) ClearFaxPairs(c *fiber.Ctx) error {
	q := fh.Handler.DB.Where("tenant_id = ?", middleware.GetTenantID(c))
	if id := c.Query("id"); id != "" {
		q = q.Where("id = ?", id)
	}
	res := q.Delete(&models.FaxPairState{})
	return c.JSON(fiber.Map{"message": "Cleared", "cleared": res.RowsAffected})
}

// DryRunFaxPolicy answers "what would a call from A to B get?", and for
// a retry, after how many failed attempts.
func (fh *FaxHandler) DryRunFaxPolicy(c *fiber.Ctx) error {
	var in struct {
		From           string `json:"from"`
		To             string `json:"to"`
		CallType       string `json:"call_type"`
		FailedAttempts int    `json:"failed_attempts"` // earlier attempts of the same job that failed
		Renegotiated   bool   `json:"renegotiated"`    // one of them renegotiated or had T.38 refused
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	country := models.TenantCountry(fh.Handler.DB, middleware.GetTenantID(c))
	if country.Number(in.From) == "" || country.Number(in.To) == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Enter both numbers"})
	}
	if in.CallType != policy.Bridge {
		in.CallType = policy.Softmodem
	}
	if in.FailedAttempts < 0 || in.FailedAttempts > 10 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "failed_attempts must be 0 to 10"})
	}
	d := policy.Resolve(fh.Handler.DB, middleware.GetTenantID(c), in.From, in.To, in.CallType, time.Now())
	var prior []models.FaxAttempt
	for i := 1; i <= in.FailedAttempts; i++ {
		p := models.FaxAttempt{Attempt: i, Outcome: models.FaxOutcomeFailure}
		if i == 1 && in.Renegotiated {
			p.Negotiations = 2
		}
		prior = append(prior, p)
	}
	policy.Escalate(&d, prior)
	return c.JSON(fiber.Map{"from": country.Number(in.From), "to": country.Number(in.To), "call_type": in.CallType,
		"decision": d, "summary": d.Summary(), "channel_vars": d.ChannelVars(true)})
}
