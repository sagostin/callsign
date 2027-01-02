package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// callRuleView is a rule as the screens show it: its steps, whatever kind of
// rule it is, and its conditions in words.
type callRuleView struct {
	models.CallHandlingRule
	Steps  models.HandlingSteps `json:"steps"`
	OnlyIf []string             `json:"only_if"`
}

func (h *Handler) viewCallRules(rules []models.CallHandlingRule) []callRuleView {
	out := make([]callRuleView, 0, len(rules))
	for i := range rules {
		r := &rules[i]
		var owner *models.Extension
		if r.ExtensionID != nil {
			var ext models.Extension
			if h.DB.Limit(1).Find(&ext, *r.ExtensionID).Error == nil && ext.ID != 0 {
				owner = &ext
			}
		}
		out = append(out, callRuleView{*r, r.StepsOf().NameGreetings(h.DB, r.TenantID, owner), r.Conditions.Describe(h.DB, r.TenantID)})
	}
	return out
}

// GetCallHandling returns an extension's whole call handling as one list:
// at each point of a call, the rows that are tried, in order, and where each
// comes from. It is what calls to the extension do (models/call_list.go).
// rules are the extension's own, those that are off included.
func (h *Handler) GetCallHandling(c *fiber.Ctx) error {
	ext := h.callHandlingExtension(c)
	if ext == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	type row struct {
		models.HandlingRow
		OnlyIf []string `json:"only_if"`
	}
	list := models.LoadCallHandling(h.DB, ext)
	out := fiber.Map{}
	for _, when := range models.HandlingEvents {
		rows := []row{}
		for _, r := range list.Rows(when) {
			r.Steps = r.Steps.NameGreetings(h.DB, ext.TenantID, ext)
			rows = append(rows, row{r, r.Conditions.Describe(h.DB, ext.TenantID)})
		}
		out[string(when)] = rows
	}
	var rules []models.CallHandlingRule
	if err := h.DB.Where("extension_id = ? AND tenant_id = ?", ext.ID, ext.TenantID).Order("priority, id").Find(&rules).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the call handling"})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{
		"settings":     h.callHandlingSettings(ext),
		"ring_timeout": models.RingTimeout(h.DB, ext),
		"rows":         out,
		"rules":        h.viewCallRules(rules),
		"locks":        list.Locks(),
	}})
}

// callHandlingExtension is the extension a request is about: the portal's
// own (PortalCallHandling), else the one in the path.
func (h *Handler) callHandlingExtension(c *fiber.Ctx) *models.Extension {
	if ext, ok := c.Locals(ownExtension).(*models.Extension); ok {
		return ext
	}
	extID, _ := strconv.Atoi(c.Params("ext"))
	var ext models.Extension
	if h.DB.Where("id = ? AND tenant_id = ?", extID, middleware.GetTenantID(c)).First(&ext).Error != nil {
		return nil
	}
	return &ext
}

// callHandlingSettings are the settings that make rows of their own, as they
// are saved, and what an extension without its own would have (inherited).
func (h *Handler) callHandlingSettings(ext *models.Extension) fiber.Map {
	bare := *ext
	bare.CallTimeout = nil
	for _, ev := range []models.RuleEvent{models.RuleOnPhone, models.RuleNoAnswer, models.RuleUnavailable} {
		bare.SetForward(ev, nil)
	}
	return fiber.Map{
		"do_not_disturb":                          ext.DoNotDisturb,
		"call_timeout":                            ext.CallTimeout,
		"forward_all_enabled":                     ext.ForwardAllEnabled,
		"forward_all_destination":                 ext.ForwardAllDestination,
		"forward_busy_enabled":                    ext.ForwardBusyEnabled,
		"forward_busy_destination":                ext.ForwardBusyDestination,
		"forward_no_answer_enabled":               ext.ForwardNoAnswerEnabled,
		"forward_no_answer_destination":           ext.ForwardNoAnswerDestination,
		"forward_user_not_registered_enabled":     ext.ForwardUserNotRegisteredEnabled,
		"forward_user_not_registered_destination": ext.ForwardUserNotRegisteredDestination,
		"no_answer_action":                        ext.NoAnswerAction,
		"no_answer_forward_to":                    ext.NoAnswerForwardTo,
		"follow_me_enabled":                       ext.FollowMeEnabled,
		"follow_me_destinations":                  ext.FollowMeList(),
		"inherited": fiber.Map{
			"ring_timeout":           models.RingTimeout(h.DB, &bare),
			"forward_busy":           models.EffectiveForward(h.DB, &bare, models.RuleOnPhone),
			"forward_no_answer":      models.EffectiveForward(h.DB, &bare, models.RuleNoAnswer),
			"forward_not_registered": models.EffectiveForward(h.DB, &bare, models.RuleUnavailable),
		},
	}
}

// GetCallHandlingChoices lists what a rule's conditions can name.
func (h *Handler) GetCallHandlingChoices(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	type choice struct {
		ID   uint   `json:"id"`
		Name string `json:"name"`
	}
	named := func(model interface{}, q string, args ...interface{}) []choice {
		out := []choice{}
		h.DB.Model(model).Select("id, name").Where("tenant_id = ?", tenantID).Where(q, args...).Order("name, id").Scan(&out)
		return out
	}
	// The greetings include the extension's own when the request names one.
	var ext *models.Extension
	if own, ok := c.Locals(ownExtension).(*models.Extension); ok {
		ext = own
	} else if id := c.QueryInt("extension"); id > 0 {
		var e models.Extension
		if h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).Limit(1).Find(&e).Error == nil && e.ID != 0 {
			ext = &e
		}
	}
	numbers := []string{}
	h.DB.Model(&models.Destination{}).Where("tenant_id = ? AND enabled = ?", tenantID, true).Order("destination_number").Pluck("destination_number", &numbers)
	return c.JSON(fiber.Map{"data": fiber.Map{
		"time_conditions": named(&models.TimeCondition{}, "enabled = ?", true),
		"number_lists":    named(&models.NumberList{}, "1 = 1"),
		"holiday_lists":   named(&models.HolidayList{}, "enabled = ?", true),
		"numbers":         numbers,
		"greetings":       models.GreetingChoices(h.DB, tenantID, ext),
	}})
}

// TryCallHandling follows a made-up call through an extension's call
// handling. Nothing rings.
func (h *Handler) TryCallHandling(c *fiber.Ctx) error {
	ext := h.callHandlingExtension(c)
	if ext == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	var in struct {
		Caller string `json:"caller"`
		Name   string `json:"name"`
		Called string `json:"called"`
		At     string `json:"at"`   // 2026-12-29T14:30 in the extension's time zone, now if empty
		Goes   string `json:"goes"` // answered, on_phone, no_answer, offline or dnd
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "That call can't be read"})
	}
	goes := models.RuleEvent(in.Goes)
	switch goes {
	case "":
		goes = models.RuleNoAnswer
	case models.TryAnswered, models.RuleOnPhone, models.RuleNoAnswer, models.RuleOffline, models.RuleDND:
	default:
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Choose how the call goes: answered, on_phone, no_answer, offline or dnd"})
	}
	loc := models.ZoneOf(h.DB, ext.TenantID, ext)
	call := models.RuleCall{CallerNumber: strings.TrimSpace(in.Caller), CallerName: strings.TrimSpace(in.Name), Called: strings.TrimSpace(in.Called), At: models.SwitchNow().In(loc),
		Line: h.ESLManager.LineState(h.tenantDomain(ext.TenantID))}
	if in.At != "" {
		at, err := time.ParseInLocation("2006-01-02T15:04", in.At, loc)
		if err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Write the time like 2026-12-29T14:30"})
		}
		call.At = at
	}
	from := ""
	if models.ExtensionDisplayName(h.DB, ext.TenantID, call.CallerNumber) != "" {
		from = call.CallerNumber
	}
	return c.JSON(fiber.Map{"data": fiber.Map{
		"at":     call.At.Format("2006-01-02T15:04"),
		"zone":   loc.String(),
		"stages": models.TryCall(h.DB, ext, call, from, goes),
	}})
}

// readCallRule reads a rule from the request onto rule, which keeps what the
// request leaves out, and checks it. A rule that's off may be unfinished.
func (h *Handler) readCallRule(c *fiber.Ctx, rule *models.CallHandlingRule) error {
	in := struct {
		Name         *string                          `json:"name"`
		Description  *string                          `json:"description"`
		Priority     *int                             `json:"priority"`
		Enabled      *bool                            `json:"enabled"`
		Events       *models.CallHandlingEvents       `json:"events"`
		Conditions   *models.CallHandlingConditions   `json:"conditions"`
		ActionType   *string                          `json:"action_type"`
		ActionTarget *string                          `json:"action_target"`
		ActionParams *models.CallHandlingActionParams `json:"action_params"`
		Steps        *models.HandlingSteps            `json:"steps"`
	}{}
	if err := c.BodyParser(&in); err != nil {
		return errors.New("That rule can't be read")
	}
	set(&rule.Name, in.Name)
	set(&rule.Description, in.Description)
	set(&rule.Enabled, in.Enabled)
	set(&rule.Events, in.Events)
	had := rule.Conditions
	set(&rule.Conditions, in.Conditions)
	set(&rule.ActionType, in.ActionType)
	set(&rule.ActionTarget, in.ActionTarget)
	set(&rule.ActionParams, in.ActionParams)
	set(&rule.Steps, in.Steps)
	if in.Priority != nil && *in.Priority > 0 {
		rule.Priority = *in.Priority
	}
	if rule.Name = strings.TrimSpace(rule.Name); rule.Name == "" {
		return errors.New("Give the rule a name")
	}
	if rule.ActionType != models.RuleActionSteps {
		rule.Steps = nil
	}
	if !rule.Enabled {
		return nil
	}
	if in.Events != nil && rule.Events == (models.CallHandlingEvents{}) {
		return errors.New("Choose when the rule applies")
	}
	if in.Conditions != nil {
		for _, cond := range rule.Conditions {
			if err := cond.Check(h.DB, rule.TenantID); err != nil {
				return errors.New(sentence(err))
			}
			if h.hiddenFromUser(c, cond, had) {
				return errors.New("Choose whose availability to check")
			}
		}
	}
	if rule.ActionType == models.RuleActionSteps {
		steps, err := rule.Steps.Clean(rule.Events)
		if err != nil {
			return errors.New(sentence(err))
		}
		var owner *models.Extension
		if rule.ExtensionID != nil {
			owner = &models.Extension{}
			if err := h.DB.Where("id = ? AND tenant_id = ?", *rule.ExtensionID, rule.TenantID).First(owner).Error; err != nil {
				return errors.New("Extension not found")
			}
		}
		if in.Steps != nil {
			if err := steps.CheckGreetings(h.DB, rule.TenantID, owner); err != nil {
				return errors.New(sentence(err))
			}
		}
		rule.Steps = steps
	}
	return nil
}

// hiddenFromUser reports whether a portal user's rule would watch someone
// left out of the directory. A condition an admin put there may stay.
func (h *Handler) hiddenFromUser(c *fiber.Ctx, cond models.CallHandlingCondition, had models.CallHandlingConditions) bool {
	own, ok := c.Locals(ownExtension).(*models.Extension)
	who := strings.TrimSpace(fmt.Sprint(cond.Value))
	if !ok || cond.Type != models.CondAvailability || who == models.AvailabilityOwn || who == own.Extension {
		return false
	}
	for _, x := range had {
		if x.Type == cond.Type && strings.TrimSpace(fmt.Sprint(x.Value)) == who {
			return false
		}
	}
	var hidden int64
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ? AND directory_visible = ?", own.TenantID, who, false).Count(&hidden)
	return hidden > 0
}

func set[T any](to *T, from *T) {
	if from != nil {
		*to = *from
	}
}

// createCallRule saves a new rule at the end of its owner's list, unless it
// says where.
func (h *Handler) createCallRule(rule *models.CallHandlingRule, owner string, id uint) error {
	if rule.Priority == 0 {
		var last int
		h.DB.Model(&models.CallHandlingRule{}).Where(owner+" = ?", id).Select("COALESCE(MAX(priority), 0)").Scan(&last)
		rule.Priority = last + 10
	}
	off := !rule.Enabled // the column's default would turn it on
	if err := h.DB.Create(rule).Error; err != nil {
		return err
	}
	if off {
		rule.Enabled = false
		return h.DB.Model(rule).Update("enabled", false).Error
	}
	return nil
}

// ListCallHandlingRules lists call handling rules for an extension
func (h *Handler) ListCallHandlingRules(c *fiber.Ctx) error {
	ext := h.callHandlingExtension(c)
	if ext == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}

	var rules []models.CallHandlingRule
	if err := h.DB.Where("extension_id = ? AND tenant_id = ?", ext.ID, ext.TenantID).
		Order("priority ASC, id ASC").
		Find(&rules).Error; err != nil {
		h.logError("CALL", "ListCallHandlingRules: Failed to load call handling rules", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load call handling rules"})
	}

	return c.JSON(fiber.Map{"data": h.viewCallRules(rules)})
}

// CreateCallHandlingRule creates a new call handling rule for an extension
func (h *Handler) CreateCallHandlingRule(c *fiber.Ctx) error {
	ext := h.callHandlingExtension(c)
	if ext == nil {
		h.logWarn("CALL", "CreateCallHandlingRule: Extension not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}

	rule := models.CallHandlingRule{TenantID: ext.TenantID, ExtensionID: &ext.ID, Enabled: true}
	if err := h.readCallRule(c, &rule); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if why := models.CallLocksOf(h.DB, ext).RefusesRule(&rule); why != "" {
		return callLocked(c, why)
	}
	if err := h.createCallRule(&rule, "extension_id", ext.ID); err != nil {
		h.logError("CALL", "CreateCallHandlingRule: Failed to create call handling rule", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create call handling rule"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": h.viewCallRules([]models.CallHandlingRule{rule})[0], "message": "Call handling rule created"})
}

// UpdateCallHandlingRule updates a call handling rule
func (h *Handler) UpdateCallHandlingRule(c *fiber.Ctx) error {
	ext := h.callHandlingExtension(c)
	if ext == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	ruleID, _ := strconv.Atoi(c.Params("ruleId"))

	var rule models.CallHandlingRule
	if err := h.DB.Where("id = ? AND extension_id = ? AND tenant_id = ?", ruleID, ext.ID, ext.TenantID).First(&rule).Error; err != nil {
		h.logWarn("CALL", "UpdateCallHandlingRule: Call handling rule not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call handling rule not found"})
	}

	if err := h.readCallRule(c, &rule); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if why := models.CallLocksOf(h.DB, ext).RefusesRule(&rule); why != "" {
		return callLocked(c, why)
	}

	if err := h.DB.Save(&rule).Error; err != nil {
		h.logError("CALL", "UpdateCallHandlingRule: Failed to update call handling rule", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update call handling rule"})
	}

	return c.JSON(fiber.Map{"data": h.viewCallRules([]models.CallHandlingRule{rule})[0], "message": "Call handling rule updated"})
}

// DeleteCallHandlingRule deletes a call handling rule
func (h *Handler) DeleteCallHandlingRule(c *fiber.Ctx) error {
	ext := h.callHandlingExtension(c)
	if ext == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}
	ruleID, _ := strconv.Atoi(c.Params("ruleId"))

	if err := h.DB.Where("id = ? AND extension_id = ? AND tenant_id = ?", ruleID, ext.ID, ext.TenantID).
		Delete(&models.CallHandlingRule{}).Error; err != nil {
		h.logError("CALL", "DeleteCallHandlingRule: Failed to delete call handling rule", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete call handling rule"})
	}

	return c.JSON(fiber.Map{"message": "Call handling rule deleted"})
}

// ReorderCallHandlingRules updates priorities for drag-drop reordering
func (h *Handler) ReorderCallHandlingRules(c *fiber.Ctx) error {
	ext := h.callHandlingExtension(c)
	if ext == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}

	var input struct {
		RuleIDs []uint `json:"rule_ids"` // Ordered list of rule IDs
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	// Update priorities in order
	for i, ruleID := range input.RuleIDs {
		h.DB.Model(&models.CallHandlingRule{}).
			Where("id = ? AND extension_id = ? AND tenant_id = ?", ruleID, ext.ID, ext.TenantID).
			Update("priority", (i+1)*10)
	}

	return c.JSON(fiber.Map{"message": "Rules reordered"})
}

// ============ Profile-level Call Handling Rules ============

// ListProfileCallHandlingRules lists call handling rules for a profile
func (h *Handler) ListProfileCallHandlingRules(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	profileID, _ := strconv.Atoi(c.Params("id"))

	var rules []models.CallHandlingRule
	if err := h.DB.Where("profile_id = ? AND tenant_id = ?", profileID, tenantID).
		Order("priority ASC, id ASC").
		Find(&rules).Error; err != nil {
		h.logError("CALL", "ListProfileCallHandlingRules: Failed to load call handling rules", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load call handling rules"})
	}

	return c.JSON(fiber.Map{"data": h.viewCallRules(rules)})
}

// CreateProfileCallHandlingRule creates a new call handling rule for a profile
func (h *Handler) CreateProfileCallHandlingRule(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	profileID, _ := strconv.Atoi(c.Params("id"))

	// Verify profile belongs to tenant
	var profile models.ExtensionProfile
	if err := h.DB.Where("id = ? AND tenant_id = ?", profileID, tenantID).First(&profile).Error; err != nil {
		h.logWarn("CALL", "CreateProfileCallHandlingRule: Extension profile not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension profile not found"})
	}

	id := uint(profileID)
	rule := models.CallHandlingRule{TenantID: tenantID, ProfileID: &id, Enabled: true}
	if err := h.readCallRule(c, &rule); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.createCallRule(&rule, "profile_id", id); err != nil {
		h.logError("CALL", "CreateProfileCallHandlingRule: Failed to create call handling rule", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create call handling rule"})
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": h.viewCallRules([]models.CallHandlingRule{rule})[0], "message": "Call handling rule created"})
}

// UpdateProfileCallHandlingRule updates a profile call handling rule
func (h *Handler) UpdateProfileCallHandlingRule(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	ruleID, _ := strconv.Atoi(c.Params("ruleId"))
	profileID, _ := strconv.Atoi(c.Params("id"))

	var rule models.CallHandlingRule
	if err := h.DB.Where("id = ? AND profile_id = ? AND tenant_id = ?", ruleID, profileID, tenantID).First(&rule).Error; err != nil {
		h.logWarn("CALL", "UpdateProfileCallHandlingRule: Call handling rule not found", h.reqFields(c, nil))
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call handling rule not found"})
	}

	if err := h.readCallRule(c, &rule); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Save(&rule).Error; err != nil {
		h.logError("CALL", "UpdateProfileCallHandlingRule: Failed to update call handling rule", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update call handling rule"})
	}

	return c.JSON(fiber.Map{"data": h.viewCallRules([]models.CallHandlingRule{rule})[0], "message": "Call handling rule updated"})
}

// DeleteProfileCallHandlingRule deletes a profile call handling rule
func (h *Handler) DeleteProfileCallHandlingRule(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	ruleID, _ := strconv.Atoi(c.Params("ruleId"))
	profileID, _ := strconv.Atoi(c.Params("id"))

	if err := h.DB.Where("id = ? AND profile_id = ? AND tenant_id = ?", ruleID, profileID, tenantID).
		Delete(&models.CallHandlingRule{}).Error; err != nil {
		h.logError("CALL", "DeleteProfileCallHandlingRule: Failed to delete call handling rule", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete call handling rule"})
	}

	return c.JSON(fiber.Map{"message": "Call handling rule deleted"})
}

// ReorderProfileCallHandlingRules updates priorities for a profile's rules
func (h *Handler) ReorderProfileCallHandlingRules(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	profileID, _ := strconv.Atoi(c.Params("id"))

	var input struct {
		RuleIDs []uint `json:"rule_ids"`
	}
	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	for i, ruleID := range input.RuleIDs {
		h.DB.Model(&models.CallHandlingRule{}).
			Where("id = ? AND profile_id = ? AND tenant_id = ?", ruleID, profileID, tenantID).
			Update("priority", (i+1)*10)
	}

	return c.JSON(fiber.Map{"message": "Rules reordered"})
}
