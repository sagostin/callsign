package handlers

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// A tenant's own routing rules (models.RoutingRules): an ordered table
// tried before the provider's. They send calls to trunks and global rules
// the provider has allowed the tenant or to something inside it, or refuse
// them.

// maxTenantRules bounds what one call has to look through.
const maxTenantRules = 200

func tenantRules(db *gorm.DB, tenantID uint) *gorm.DB {
	return db.Where("tenant_id = ?", tenantID).Order(`"order" ASC, id ASC`)
}

// routeChoice is a trunk or global rule, by name: a tenant isn't shown the
// provider's settings.
type routeChoice struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Enabled     bool   `json:"enabled"`
	OnlyPicked  bool   `json:"only_picked,omitempty"` // global rules
	NeedsCode   bool   `json:"needs_code,omitempty"`  // global rules
	Owned       bool   `json:"owned,omitempty"`       // the tenant's own trunk
	Allowed     bool   `json:"allowed"`
	NamesTrunks bool   `json:"names_trunks,omitempty"` // number lists
}

// routeChoices are the trunks and global rules a tenant could be allowed,
// marked with those it is.
func (h *Handler) routeChoices(tenantID uint) (trunks, rules []routeChoice, err error) {
	okTrunks, okRules, err := models.RoutingGrants(h.DB, tenantID)
	if err != nil {
		return nil, nil, err
	}
	var gws []models.Gateway
	if err := h.DB.Where("tenant_id IS NULL OR tenant_id = ?", tenantID).Order("gateway_name").Find(&gws).Error; err != nil {
		return nil, nil, err
	}
	var globals []models.DefaultOutboundRoute
	if err := h.DB.Where("tenant_id IS NULL").Order(`"order" ASC, id ASC`).Find(&globals).Error; err != nil {
		return nil, nil, err
	}
	limit, err := models.OwnTrunkLimit(h.DB, tenantID)
	if err != nil {
		return nil, nil, err
	}
	trunks, rules = []routeChoice{}, []routeChoice{}
	for _, g := range gws {
		own := g.TenantID != nil
		g.Enabled = g.Enabled && (!g.ByTenant || limit > 0)
		trunks = append(trunks, routeChoice{ID: g.ID, Name: g.GatewayName, Description: g.Description, Enabled: g.Enabled, Owned: own, Allowed: own || okTrunks[g.ID]})
	}
	for _, r := range globals {
		rules = append(rules, routeChoice{ID: r.ID, Name: r.Name, Description: r.Description, Enabled: r.Enabled, OnlyPicked: r.OnlyPicked, NeedsCode: r.NeedsCode, Allowed: okRules[r.ID]})
	}
	return trunks, rules, nil
}

func allowedOnly(list []routeChoice) []routeChoice {
	out := []routeChoice{}
	for _, c := range list {
		if c.Allowed {
			out = append(out, c)
		}
	}
	return out
}

// callerIDNameRE is a display name that is safe in a dialplan and a header.
var callerIDNameRE = regexp.MustCompile(`^[\p{L}\p{N} .,&'()+/-]{0,64}$`)

// applyTenantConditions checks who and when a tenant's rule is for, and the
// caller ID it shows.
func (h *Handler) applyTenantConditions(in outboundRouteInput, r *models.DefaultOutboundRoute) error {
	tenantID := *r.TenantID
	tags, err := models.NormalizeTags(in.Tags)
	if err != nil {
		return fmt.Errorf("Tags: %w", err)
	}
	out := in.Action == "" || in.Action == models.RouteToTrunk || in.Action == models.RouteToGlobal
	r.NeedsCode = in.NeedsCode != nil && *in.NeedsCode && out
	r.Tags, r.OthersRefused = tags, in.OthersRefused && !r.NeedsCode && len(tags) > 0 && in.Action != models.RouteRefuse
	if err := in.applyAnyCode(r); err != nil {
		return err
	}
	r.TimeConditionID, r.OutsideHours = nil, false
	if in.TimeConditionID != nil && *in.TimeConditionID != 0 {
		var n int64
		h.DB.Model(&models.TimeCondition{}).Where("id = ? AND tenant_id = ?", *in.TimeConditionID, tenantID).Count(&n)
		if n == 0 {
			return fmt.Errorf("That time condition doesn't exist")
		}
		r.TimeConditionID, r.OutsideHours = in.TimeConditionID, in.OutsideHours
	}
	r.CallerIDNumber, r.CallerIDName = "", ""
	if number := strings.TrimSpace(in.CallerIDNumber); number != "" && out {
		name := strings.TrimSpace(in.CallerIDName)
		if !models.TenantHasNumber(h.DB, tenantID, number) || !models.ValidCallerIDNumber(number) {
			return fmt.Errorf("The caller ID must be one of your numbers")
		}
		if !callerIDNameRE.MatchString(name) {
			return fmt.Errorf("The caller ID name can have up to 64 letters, digits and simple punctuation")
		}
		r.CallerIDNumber, r.CallerIDName = number, name
	}
	return nil
}

// insideType reports whether a rule can send calls to this type. Outside
// numbers and hanging up aren't: rules send calls out and refuse them in
// their own ways.
func insideType(t string) bool {
	d, ok := models.LookupDestinationType(t)
	return ok && d.Type != models.DestExternal && d.Type != models.DestHangup
}

// applyTenantTarget checks where a tenant's rule sends calls, against what
// the provider allows it.
func (h *Handler) applyTenantTarget(in outboundRouteInput, r *models.DefaultOutboundRoute) error {
	trunks, rules, err := h.routeChoices(*r.TenantID)
	if err != nil {
		return fmt.Errorf("Couldn't load your trunks")
	}
	allowed := func(list []routeChoice, id uint) bool {
		for _, c := range list {
			if c.ID == id && c.Allowed {
				return true
			}
		}
		return false
	}
	r.GatewayID, r.Gateway2ID, r.GlobalRouteID, r.DestType, r.DestTarget = 0, nil, nil, "", ""
	switch in.Action {
	case "", models.RouteToTrunk:
		in.Action = models.RouteToTrunk
		if !allowed(trunks, in.GatewayID) {
			return fmt.Errorf("Pick a trunk you can use")
		}
		r.GatewayID = in.GatewayID
		if in.Gateway2ID != nil && *in.Gateway2ID != 0 {
			if *in.Gateway2ID == in.GatewayID {
				return fmt.Errorf("The spare trunk must be a different one")
			}
			if !allowed(trunks, *in.Gateway2ID) {
				return fmt.Errorf("Pick a spare trunk you can use")
			}
			r.Gateway2ID = in.Gateway2ID
		}
	case models.RouteToGlobal:
		if in.GlobalRouteID == nil || !allowed(rules, *in.GlobalRouteID) {
			return fmt.Errorf("Pick a global route you can use")
		}
		r.GlobalRouteID = in.GlobalRouteID
	case models.RouteRefuse:
		r.StripDigits, r.PrependDigits = 0, ""
	case models.RouteInside:
		if !insideType(in.DestType) {
			return fmt.Errorf("Pick where the call goes")
		}
		if err := models.ValidateDestination(h.DB, *r.TenantID, in.DestType, in.DestTarget); err != nil {
			return err
		}
		r.DestType, r.DestTarget = in.DestType, strings.TrimSpace(in.DestTarget)
		r.StripDigits, r.PrependDigits = 0, ""
	default:
		return fmt.Errorf("Send the call to a trunk, a global route or a destination of yours, or refuse it")
	}
	r.Action = in.Action
	return nil
}

type routingRuleView struct {
	models.DefaultOutboundRoute
	Problem string `json:"problem,omitempty"` // why calls pass it over
	// CallerIDGone: the number to show isn't the tenant's any more, so calls
	// show the caller's usual one.
	CallerIDGone bool   `json:"caller_id_gone,omitempty"`
	Destination  string `json:"destination,omitempty"`
}

type scheduleChoice struct {
	ID      uint   `json:"id"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

// ListRoutingRulesOfTenant: GET /api/routing-rules
func (h *Handler) ListRoutingRulesOfTenant(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var own []models.DefaultOutboundRoute
	err := tenantRules(h.DB, tenantID).Find(&own).Error
	trunks, globals, err2 := h.routeChoices(tenantID)
	inUse, err3 := models.AllRoutingRules(h.DB, tenantID)
	tags, err4 := models.TenantTags(h.DB, tenantID)
	lists, err7 := h.listChoices(tenantID)
	schedules, numbers := []scheduleChoice{}, []string{}
	err5 := h.DB.Model(&models.TimeCondition{}).Select("id, name, enabled").Where("tenant_id = ?", tenantID).Order("name").Scan(&schedules).Error
	err6 := h.DB.Model(&models.Destination{}).Where("tenant_id = ?", tenantID).Order("destination_number").Pluck("destination_number", &numbers).Error
	if errors.Join(err, err2, err3, err4, err5, err6, err7) != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the routing rules"})
	}
	problems := map[uint]string{}
	for _, r := range inUse {
		problems[r.Route.ID] = r.Problem
	}
	out := make([]routingRuleView, len(own))
	for i := range own {
		r := &own[i]
		out[i] = routingRuleView{DefaultOutboundRoute: *r, Problem: problems[r.ID],
			CallerIDGone: r.CallerIDNumber != "" && !containsStr(numbers, r.CallerIDNumber)}
		if r.Action == models.RouteInside {
			out[i].Destination = models.DestinationLabel(h.DB, tenantID, r.DestType, r.DestTarget)
		}
	}
	classes := []string{}
	for _, cl := range OutboundRouteClasses {
		if cl != models.TollEmergency {
			classes = append(classes, cl)
		}
	}
	return c.JSON(fiber.Map{"data": out, "trunks": allowedOnly(trunks), "global_routes": allowedOnly(globals), "classes": classes,
		"tags": tags, "lists": allowedOnly(lists), "schedules": schedules, "numbers": numbers})
}

func (h *Handler) saveRoutingRule(c *fiber.Ctx, r *models.DefaultOutboundRoute) error {
	var in outboundRouteInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	in.Order, in.OnlyPicked = r.Order, nil // the order changes with the whole table's
	if err := h.applyOutboundRoute(in, r); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	status := http.StatusOK
	var err error
	if r.ID == 0 {
		status = http.StatusCreated
		enabled := r.Enabled
		if err = h.DB.Create(r).Error; err == nil && !enabled { // default:true swallows false on insert
			err = h.DB.Model(r).Update("enabled", false).Error
		}
	} else {
		err = h.DB.Select("*").Omit("created_at", "uuid").Save(r).Error
	}
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the routing rule"})
	}
	h.flushXMLCache()
	return c.Status(status).JSON(fiber.Map{"data": r})
}

// CreateRoutingRuleOfTenant: POST /api/routing-rules. It goes last.
func (h *Handler) CreateRoutingRuleOfTenant(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Pick a tenant first"})
	}
	var last struct {
		N   int64
		Top int
	}
	h.DB.Model(&models.DefaultOutboundRoute{}).Select(`count(*) AS n, COALESCE(MAX("order"), 0) AS top`).
		Where("tenant_id = ?", tenantID).Scan(&last)
	if last.N >= maxTenantRules {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("A tenant can have %d routing rules", maxTenantRules)})
	}
	return h.saveRoutingRule(c, &models.DefaultOutboundRoute{TenantID: &tenantID, Enabled: true, Order: last.Top + 1})
}

func (h *Handler) routingRuleOfTenant(c *fiber.Ctx) (*models.DefaultOutboundRoute, bool) {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)
	var r models.DefaultOutboundRoute
	err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&r).Error
	return &r, err == nil
}

// UpdateRoutingRuleOfTenant: PUT /api/routing-rules/:id
func (h *Handler) UpdateRoutingRuleOfTenant(c *fiber.Ctx) error {
	r, ok := h.routingRuleOfTenant(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Routing rule not found"})
	}
	return h.saveRoutingRule(c, r)
}

// SwitchRoutingRuleOfTenant: PUT /api/routing-rules/:id/enabled. Apart from
// the update, so a rule whose trunk is no longer allowed can be turned off.
func (h *Handler) SwitchRoutingRuleOfTenant(c *fiber.Ctx) error {
	r, ok := h.routingRuleOfTenant(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Routing rule not found"})
	}
	var in struct {
		Enabled *bool `json:"enabled"`
	}
	if err := c.BodyParser(&in); err != nil || in.Enabled == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Say whether the rule is on"})
	}
	if err := h.DB.Model(r).Update("enabled", *in.Enabled).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't change the routing rule"})
	}
	h.flushXMLCache()
	return c.JSON(fiber.Map{"data": r})
}

// DeleteRoutingRuleOfTenant: DELETE /api/routing-rules/:id
func (h *Handler) DeleteRoutingRuleOfTenant(c *fiber.Ctx) error {
	r, ok := h.routingRuleOfTenant(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Routing rule not found"})
	}
	if err := h.DB.Delete(r).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the routing rule"})
	}
	h.flushXMLCache()
	return c.JSON(fiber.Map{"message": "Routing rule deleted"})
}

// ReorderRoutingRulesOfTenant: PUT /api/routing-rules/order, with every
// rule's id, first to last.
func (h *Handler) ReorderRoutingRulesOfTenant(c *fiber.Ctx) error {
	var in struct {
		IDs []uint `json:"ids"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	tenantID := middleware.GetTenantID(c)
	var ids []uint
	if err := tenantRules(h.DB.Model(&models.DefaultOutboundRoute{}), tenantID).Pluck("id", &ids).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't change the order"})
	}
	left := map[uint]bool{}
	for _, id := range ids {
		left[id] = true
	}
	for _, id := range in.IDs {
		if !left[id] {
			left = nil
			break
		}
		delete(left, id)
	}
	if left == nil || len(left) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "The rules have changed since this page loaded. Reload it and try again."})
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		for i, id := range in.IDs {
			if err := tx.Model(&models.DefaultOutboundRoute{}).Where("id = ? AND tenant_id = ?", id, tenantID).Update("order", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't change the order"})
	}
	h.flushXMLCache()
	return c.JSON(fiber.Map{"message": "Order saved"})
}

var (
	dialPunctuationRE = regexp.MustCompile(`[\s().-]`)
	dialableRE        = regexp.MustCompile(`^\+?[0-9*#]{1,32}$`)
)

// TryRoutingRules: POST /api/routing-rules/test. What would happen to a
// call to number from extension (or from nobody in particular). It places
// no call.
func (h *Handler) TryRoutingRules(c *fiber.Ctx) error {
	var in struct {
		Number    string `json:"number"`
		Extension string `json:"extension"`
		// At is when the call would be made, now if left out.
		At *time.Time `json:"at"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	number := dialPunctuationRE.ReplaceAllString(in.Number, "")
	if !dialableRE.MatchString(number) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter a number as someone would dial it"})
	}
	tenantID := middleware.GetTenantID(c)
	call := models.RouteCall{Number: number}
	if in.At != nil {
		call.At = *in.At
	}
	if in.Extension = strings.TrimSpace(in.Extension); in.Extension != "" {
		var ext models.Extension
		if h.DB.Where("tenant_id = ? AND extension = ?", tenantID, in.Extension).First(&ext).Error != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "There's no extension " + in.Extension})
		}
		perms := models.EffectivePermissionsOf(h.DB, &ext)
		call.Extension = ext.Extension
		call.TollAllow, call.Tags, call.Location = perms.TollAllow, perms.Tags, perms.Location
	}
	trial, err := models.TryRoute(h.DB, tenantID, call)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the routing rules"})
	}
	return c.JSON(fiber.Map{"data": trial})
}

// GetTenantRouting: GET /api/system/tenants/:id/routing. The trunks and
// global rules the tenant's own rules may use.
func (h *Handler) GetTenantRouting(c *fiber.Ctx) error {
	id, ok := h.routingTenant(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	trunks, rules, err := h.routeChoices(id)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the trunks and routes"})
	}
	all, err := h.listChoices(id)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the number lists"})
	}
	lists := []routeChoice{}
	for _, l := range all {
		if !l.Owned {
			lists = append(lists, l)
		}
	}
	var used []models.DefaultOutboundRoute
	tenantRules(h.DB, id).Find(&used)
	limit, err := models.OwnTrunkLimit(h.DB, id)
	var added int64
	if err = errors.Join(err, h.DB.Model(&models.Gateway{}).Where("tenant_id = ? AND by_tenant = ?", id, true).Count(&added).Error); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the trunks and routes"})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"trunks": trunks, "global_routes": rules, "lists": lists, "rules": len(used), "own_trunks": limit, "add_numbers": models.MayAddNumbers(h.DB, id), "trunks_added": added, "max_own_trunks": models.MaxOwnTrunks}})
}

func (h *Handler) routingTenant(c *fiber.Ctx) (uint, bool) {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 32)
	var n int64
	h.DB.Model(&models.Tenant{}).Where("id = ?", id).Count(&n)
	return uint(id), n > 0
}

// SetTenantRouting: PUT /api/system/tenants/:id/routing, with the ids of
// every trunk and global rule to allow. Rules that use one taken away are
// passed over from the next call.
func (h *Handler) SetTenantRouting(c *fiber.Ctx) error {
	id, ok := h.routingTenant(c)
	if !ok {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	var in struct {
		Trunks       *[]uint `json:"trunks"`
		GlobalRoutes *[]uint `json:"global_routes"`
		Lists        *[]uint `json:"lists"` // left as they are when missing
		OwnTrunks    *int    `json:"own_trunks"`
		AddNumbers   *bool   `json:"add_numbers"` // left as it is when missing
	}
	if err := c.BodyParser(&in); err != nil || in.Trunks == nil || in.GlobalRoutes == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Send the trunks and the global routes to allow"})
	}
	var grants []models.RoutingGrant
	type choice struct {
		kind  string
		ids   []uint
		model interface{}
	}
	sets := []choice{{models.GrantTrunk, *in.Trunks, &models.Gateway{}}, {models.GrantRule, *in.GlobalRoutes, &models.DefaultOutboundRoute{}}}
	kinds := []string{models.GrantTrunk, models.GrantRule}
	if in.Lists != nil {
		sets, kinds = append(sets, choice{models.GrantList, *in.Lists, &models.NumberList{}}), append(kinds, models.GrantList)
	}
	if in.OwnTrunks != nil {
		if *in.OwnTrunks < 0 || *in.OwnTrunks > models.MaxOwnTrunks {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": fmt.Sprintf("A tenant can have up to %d trunks of its own", models.MaxOwnTrunks)})
		}
		kinds = append(kinds, models.GrantOwnTrunks)
		if *in.OwnTrunks > 0 {
			grants = append(grants, models.RoutingGrant{TenantID: id, Kind: models.GrantOwnTrunks, TargetID: uint(*in.OwnTrunks)})
		}
	}
	if in.AddNumbers != nil {
		kinds = append(kinds, models.GrantNumbers)
		if *in.AddNumbers {
			grants = append(grants, models.RoutingGrant{TenantID: id, Kind: models.GrantNumbers, TargetID: 1})
		}
	}
	for _, set := range sets {
		seen := map[uint]bool{}
		for _, target := range set.ids {
			if !seen[target] {
				seen[target] = true
				grants = append(grants, models.RoutingGrant{TenantID: id, Kind: set.kind, TargetID: target})
			}
		}
		var n int64
		if len(seen) > 0 {
			h.DB.Model(set.model).Where("id IN ? AND tenant_id IS NULL", set.ids).Count(&n)
		}
		if int(n) != len(seen) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "One of those is gone, or belongs to a tenant. Reload the page and try again."})
		}
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Where("tenant_id = ? AND kind IN ?", id, kinds).Delete(&models.RoutingGrant{}).Error; err != nil || len(grants) == 0 {
			return err
		}
		return tx.Create(&grants).Error
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save what the tenant may use"})
	}
	h.trunksChanged()
	return h.GetTenantRouting(c)
}
