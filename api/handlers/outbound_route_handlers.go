package handlers

import (
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// System outbound routes: which numbers go to which carrier gateway. Every
// kind of call uses them through models.PickRule.

type outboundRouteInput struct {
	Name          string `json:"name"`
	Description   string `json:"description"`
	MatchOn       string `json:"match_on"`
	DigitPrefix   string `json:"digit_prefix"`
	DigitMin      int    `json:"digit_min"`
	DigitMax      int    `json:"digit_max"`
	DialString    string `json:"dial_string"`
	GatewayID     uint   `json:"gateway_id"`
	Gateway2ID    *uint  `json:"gateway_2_id"`
	StripDigits   int    `json:"strip_digits"`
	PrependDigits string `json:"prepend_digits"`
	Order         int    `json:"order"`
	TollAllow     string `json:"toll_allow"`
	Enabled       *bool  `json:"enabled"`
	// Global rules: used only where a tenant's rule picks it.
	OnlyPicked *bool `json:"only_picked"`
	// Callers enter an account code first. Nil leaves a global rule as it is.
	NeedsCode *bool `json:"needs_code"`
	AnyCode   bool  `json:"any_code"` // whatever they enter, for the call record
	CodeMin   int   `json:"code_min"`
	CodeMax   int   `json:"code_max"`
	// Only numbers on a list, or not on it (applyNumberList).
	NumberListID *uint `json:"number_list_id"`
	NotOnList    bool  `json:"not_on_list"`
	ListTrunks   bool  `json:"list_trunks"`
	// A tenant's rules (applyTenantTarget).
	Action        string `json:"action"`
	GlobalRouteID *uint  `json:"global_route_id"`

	Tags            []string `json:"tags"`
	OthersRefused   bool     `json:"others_refused"`
	TimeConditionID *uint    `json:"time_condition_id"`
	OutsideHours    bool     `json:"outside_hours"`
	CallerIDNumber  string   `json:"caller_id_number"`
	CallerIDName    string   `json:"caller_id_name"`
	DestType        string   `json:"dest_type"`
	DestTarget      string   `json:"dest_target"`
}

// OutboundRouteClasses are the call classes a route can carry.
var OutboundRouteClasses = []string{"local", "domestic", models.TollInternational, models.TollEmergency, "premium"}

var digitsRE = regexp.MustCompile(`^\+?\d*$`)

// applyOutboundRoute validates in and copies it onto r, a global rule or
// (with its TenantID set) a tenant's.
func (h *Handler) applyOutboundRoute(in outboundRouteInput, r *models.DefaultOutboundRoute) error {
	in.Name = strings.TrimSpace(in.Name)
	in.DigitPrefix = strings.TrimSpace(in.DigitPrefix)
	in.PrependDigits = strings.TrimSpace(in.PrependDigits)
	in.DialString = strings.TrimSpace(in.DialString)
	in.TollAllow = strings.ToLower(strings.TrimSpace(in.TollAllow))
	// Lengths count digits; a leading + (routes for E.164 numbers, which
	// dialled numbers are translated to) is one more character to strip.
	prefixDigits, plus := len(strings.TrimPrefix(in.DigitPrefix, "+")), strings.HasPrefix(in.DigitPrefix, "+")
	maxStrip := in.DigitMax
	if plus {
		maxStrip++
	}
	switch {
	case in.Name == "":
		return fmt.Errorf("Give the route a name")
	case !models.ValidMatchOn(in.MatchOn):
		return fmt.Errorf("Match the number in international format or as dialled")
	case !digitsRE.MatchString(in.DigitPrefix):
		return fmt.Errorf("The prefix must be digits")
	case !digitsRE.MatchString(in.PrependDigits):
		return fmt.Errorf("Digits to add must be digits, optionally starting with +")
	case in.DialString == "" && (in.DigitMin < 1 || in.DigitMax > 20 || in.DigitMin > in.DigitMax):
		return fmt.Errorf("Number length must be between 1 and 20 digits, shortest first")
	case in.DialString == "" && prefixDigits > in.DigitMax:
		return fmt.Errorf("The prefix is longer than the longest number")
	case in.StripDigits < 0 || (in.DialString == "" && in.StripDigits > maxStrip):
		return fmt.Errorf("Digits to remove can't be more than the number's length")
	}
	if in.DialString != "" {
		re, err := regexp.Compile(in.DialString)
		if err != nil {
			return fmt.Errorf("The pattern isn't a valid regular expression")
		}
		if re.NumSubexp() < 1 && in.Action != models.RouteRefuse && in.Action != models.RouteInside {
			return fmt.Errorf("The pattern needs a (group) around the number to send")
		}
	}
	if in.TollAllow != "" && !containsStr(OutboundRouteClasses, in.TollAllow) {
		return fmt.Errorf("Unknown call class %q", in.TollAllow)
	}
	if r.TenantID == nil {
		if err := h.checkGlobalTrunks(&in); err != nil {
			return err
		}
	}

	r.Name, r.Description = in.Name, strings.TrimSpace(in.Description)
	r.MatchOn = in.MatchOn
	if r.MatchOn == "" {
		r.MatchOn = models.MatchE164
	}
	r.DigitPrefix, r.DigitMin, r.DigitMax, r.DialString = in.DigitPrefix, in.DigitMin, in.DigitMax, in.DialString
	r.StripDigits, r.PrependDigits, r.Order = in.StripDigits, in.PrependDigits, in.Order
	r.TollAllow = in.TollAllow
	if r.TollAllow == "" {
		r.TollAllow = models.OutboundRouteClass(r)
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
	}
	if r.TenantID != nil {
		if r.TollAllow == models.TollEmergency {
			r.TollAllow = "local" // open to everyone: the provider's to give
		}
		if err := h.applyTenantConditions(in, r); err != nil {
			return err
		}
		if err := h.applyTenantTarget(in, r); err != nil {
			return err
		}
		return h.applyNumberList(&in, r, r.Action == models.RouteToTrunk)
	}
	if err := h.applyNumberList(&in, r, true); err != nil {
		return err
	}
	r.GatewayID, r.Gateway2ID = in.GatewayID, in.Gateway2ID
	if in.OnlyPicked != nil {
		r.OnlyPicked = *in.OnlyPicked
	}
	if in.NeedsCode != nil {
		// The provider's tags say which codes; they aren't extensions'.
		tags, err := models.NormalizeTags(in.Tags)
		if err != nil {
			return fmt.Errorf("Tags: %w", err)
		}
		if r.NeedsCode = *in.NeedsCode; !r.NeedsCode {
			tags = nil
		} else if r.TollAllow == models.TollEmergency {
			return fmt.Errorf("Emergency calls are never asked for a code")
		}
		if r.Tags = tags; r.NeedsCode && in.AnyCode {
			r.Tags = nil
		}
		return in.applyAnyCode(r)
	}
	return nil
}

// applyAnyCode sets whether a rule that asks for a code takes any.
func (in *outboundRouteInput) applyAnyCode(r *models.DefaultOutboundRoute) error {
	r.AnyCode, r.CodeMin, r.CodeMax = false, 0, 0
	if !r.NeedsCode || !in.AnyCode {
		return nil
	}
	if in.CodeMin < 0 || in.CodeMax < 0 || in.CodeMin > models.MaxAnyCodeLen || in.CodeMax > models.MaxAnyCodeLen || (in.CodeMax > 0 && in.CodeMin > in.CodeMax) {
		return fmt.Errorf("A code has 1 to %d digits, and the shortest can't be longer than the longest", models.MaxAnyCodeLen)
	}
	r.AnyCode, r.CodeMin, r.CodeMax = true, in.CodeMin, in.CodeMax
	return nil
}

// checkGlobalTrunks checks the trunks of a rule every tenant uses: they
// can't be one tenant's.
func (h *Handler) checkGlobalTrunks(in *outboundRouteInput) error {
	find := func(id uint) (gw models.Gateway, ok bool) {
		ok = id != 0 && h.DB.Select("id", "tenant_id", "gateway_name").First(&gw, id).Error == nil
		return gw, ok
	}
	gw, ok := find(in.GatewayID)
	if !ok {
		return fmt.Errorf("Pick the gateway calls go out on")
	}
	if in.Gateway2ID != nil && *in.Gateway2ID == 0 {
		in.Gateway2ID = nil
	}
	list := []models.Gateway{gw}
	if in.Gateway2ID != nil {
		if *in.Gateway2ID == in.GatewayID {
			return fmt.Errorf("The failover gateway must be a different one")
		}
		if gw, ok = find(*in.Gateway2ID); !ok {
			return fmt.Errorf("That failover gateway doesn't exist")
		}
		list = append(list, gw)
	}
	for _, gw := range list {
		if gw.TenantID != nil {
			return fmt.Errorf("%s belongs to one tenant, so other tenants' calls can't use it", gw.GatewayName)
		}
	}
	return nil
}

func containsStr(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

func (h *Handler) ListSystemOutboundRoutes(c *fiber.Ctx) error {
	var routes []models.DefaultOutboundRoute
	if err := h.DB.Where("tenant_id IS NULL").Order(`"order" ASC, id ASC`).Find(&routes).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load outbound routes"})
	}
	return c.JSON(fiber.Map{"data": routes, "classes": OutboundRouteClasses})
}

func (h *Handler) CreateSystemOutboundRoute(c *fiber.Ctx) error {
	var in outboundRouteInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	route := models.DefaultOutboundRoute{Enabled: true}
	if err := h.applyOutboundRoute(in, &route); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	enabled := route.Enabled
	if err := h.DB.Create(&route).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create outbound route"})
	}
	if !enabled { // default:true swallows false on insert
		h.DB.Model(&route).Update("enabled", false)
		route.Enabled = false
	}
	h.flushXMLCache()
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": route})
}

func (h *Handler) UpdateSystemOutboundRoute(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	var route models.DefaultOutboundRoute
	if err := h.DB.Where("tenant_id IS NULL").First(&route, id).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Route not found"})
	}
	var in outboundRouteInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if err := h.applyOutboundRoute(in, &route); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if err := h.DB.Select("*").Omit("created_at", "uuid").Save(&route).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update outbound route"})
	}
	h.flushXMLCache()
	return c.JSON(fiber.Map{"data": route})
}

func (h *Handler) DeleteSystemOutboundRoute(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	if res := h.DB.Where("tenant_id IS NULL").Delete(&models.DefaultOutboundRoute{}, id); res.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Route not found"})
	}
	h.DB.Where("kind = ? AND target_id = ?", models.GrantRule, id).Delete(&models.RoutingGrant{})
	h.flushXMLCache()
	return c.JSON(fiber.Map{"message": "Route deleted"})
}
