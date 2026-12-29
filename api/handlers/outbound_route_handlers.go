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
}

// OutboundRouteClasses are the call classes a route can carry.
var OutboundRouteClasses = []string{"local", "domestic", models.TollInternational, models.TollEmergency, "premium"}

var digitsRE = regexp.MustCompile(`^\+?\d*$`)

// apply validates in and copies it onto r.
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
		if re.NumSubexp() < 1 {
			return fmt.Errorf("The pattern needs a (group) around the number to send")
		}
	}
	if in.TollAllow != "" && !containsStr(OutboundRouteClasses, in.TollAllow) {
		return fmt.Errorf("Unknown call class %q", in.TollAllow)
	}
	var n int64
	if in.GatewayID != 0 {
		h.DB.Model(&models.Gateway{}).Where("id = ?", in.GatewayID).Count(&n)
	}
	if n == 0 {
		return fmt.Errorf("Pick the gateway calls go out on")
	}
	if in.Gateway2ID != nil && *in.Gateway2ID == 0 {
		in.Gateway2ID = nil
	}
	if in.Gateway2ID != nil {
		if *in.Gateway2ID == in.GatewayID {
			return fmt.Errorf("The failover gateway must be a different one")
		}
		h.DB.Model(&models.Gateway{}).Where("id = ?", *in.Gateway2ID).Count(&n)
		if n == 0 {
			return fmt.Errorf("That failover gateway doesn't exist")
		}
	}

	r.Name, r.Description = in.Name, strings.TrimSpace(in.Description)
	r.MatchOn = in.MatchOn
	if r.MatchOn == "" {
		r.MatchOn = models.MatchE164
	}
	r.DigitPrefix, r.DigitMin, r.DigitMax, r.DialString = in.DigitPrefix, in.DigitMin, in.DigitMax, in.DialString
	r.GatewayID, r.Gateway2ID = in.GatewayID, in.Gateway2ID
	r.StripDigits, r.PrependDigits, r.Order = in.StripDigits, in.PrependDigits, in.Order
	r.TollAllow = in.TollAllow
	if r.TollAllow == "" {
		r.TollAllow = models.OutboundRouteClass(r)
	}
	if in.Enabled != nil {
		r.Enabled = *in.Enabled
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
	if err := h.DB.Order(`"order" ASC, id ASC`).Find(&routes).Error; err != nil {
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
	if err := h.DB.First(&route, id).Error; err != nil {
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
	if res := h.DB.Delete(&models.DefaultOutboundRoute{}, id); res.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Route not found"})
	}
	h.flushXMLCache()
	return c.JSON(fiber.Map{"message": "Route deleted"})
}
