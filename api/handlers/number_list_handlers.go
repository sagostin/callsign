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
	"callsign/services/numberlists"
	"callsign/utils/egress"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Number lists that routing rules match: a tenant's own (/number-lists) and
// the provider's (/system/number-lists). The two share these handlers.

const maxNumberLists = 20

type numberListInput struct {
	Name         string `json:"name"`
	Description  string `json:"description"`
	Country      string `json:"country"` // the provider's lists
	SourceURL    string `json:"source_url"`
	HeaderName   string `json:"header_name"`
	HeaderValue  string `json:"header_value"` // empty keeps the saved one
	EveryMinutes int    `json:"every_minutes"`
	// Numbers replaces what's on an uploaded list, when it isn't empty.
	Numbers string `json:"numbers"`
}

type numberListView struct {
	models.NumberList
	// UnknownTrunks are named by the list, but aren't trunks its rules can
	// use: those numbers go to the next trunk, or the rule's own.
	UnknownTrunks []string `json:"unknown_trunks"`
	Rules         []string `json:"rules"` // that match it
	TenantRules   int      `json:"tenant_rules,omitempty"`
	HasSecret     bool     `json:"has_secret"`
}

// RoutingChanged has the next call read its routing rules again.
func (h *Handler) RoutingChanged() { h.flushXMLCache() }

// listOwner is whose number lists a request is about, nil for the provider's.
func listOwner(c *fiber.Ctx) *uint {
	if provider, _ := c.Locals("provider_lists").(bool); provider {
		return nil
	}
	id := middleware.GetTenantID(c)
	return &id
}

func ownedLists(db *gorm.DB, owner *uint) *gorm.DB {
	if owner == nil {
		return db.Where("tenant_id IS NULL")
	}
	return db.Where("tenant_id = ?", *owner)
}

func (h *Handler) numberList(c *fiber.Ctx) (*models.NumberList, error) {
	id, _ := strconv.ParseUint(c.Params("id"), 10, 32)
	var l models.NumberList
	if ownedLists(h.DB, listOwner(c)).First(&l, id).Error != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number list not found"})
	}
	return &l, nil
}

// numberListViews adds what the page shows about lists of one owner.
func (h *Handler) numberListViews(owner *uint, lists ...models.NumberList) ([]numberListView, error) {
	var names []string
	q := h.DB.Model(&models.Gateway{})
	if owner == nil {
		q = q.Where("tenant_id IS NULL")
	} else {
		q = q.Where("tenant_id = ? OR (tenant_id IS NULL AND id IN (?))", *owner,
			h.DB.Model(&models.RoutingGrant{}).Select("target_id").Where("tenant_id = ? AND kind = ?", *owner, models.GrantTrunk))
	}
	if err := q.Pluck("gateway_name", &names).Error; err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, n := range names {
		known[strings.ToLower(n)] = true
	}
	var rules []models.DefaultOutboundRoute
	if err := h.DB.Select("id", "name", "tenant_id", "number_list_id").Where("number_list_id IS NOT NULL").Order(`"order", id`).Find(&rules).Error; err != nil {
		return nil, err
	}
	out := make([]numberListView, len(lists))
	for i, l := range lists {
		v := numberListView{NumberList: l, UnknownTrunks: []string{}, Rules: []string{}, HasSecret: l.HeaderEnc != ""}
		for _, t := range l.TrunkNames {
			if !known[strings.ToLower(t)] {
				v.UnknownTrunks = append(v.UnknownTrunks, t)
			}
		}
		for _, r := range rules {
			switch {
			case *r.NumberListID != l.ID:
			case owner == nil && r.TenantID != nil:
				v.TenantRules++
			default:
				v.Rules = append(v.Rules, r.Name)
			}
		}
		out[i] = v
	}
	return out, nil
}

func (h *Handler) sendNumberList(c *fiber.Ctx, status int, l *models.NumberList) error {
	v, err := h.numberListViews(l.TenantID, *l)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the number list"})
	}
	return c.Status(status).JSON(fiber.Map{"data": v[0]})
}

// ProviderLists makes the routes after it about the provider's lists.
func (h *Handler) ProviderLists(c *fiber.Ctx) error {
	c.Locals("provider_lists", true)
	return c.Next()
}

// ListNumberLists: GET /api/number-lists, /api/system/number-lists
func (h *Handler) ListNumberLists(c *fiber.Ctx) error {
	owner := listOwner(c)
	var lists []models.NumberList
	err := ownedLists(h.DB, owner).Order("name, id").Find(&lists).Error
	views, err2 := h.numberListViews(owner, lists...)
	if errors.Join(err, err2) != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the number lists"})
	}
	return c.JSON(fiber.Map{"data": views, "countries": models.KnownCountries()})
}

var headerNameRE = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)

// apply checks in and copies it onto l.
func (in *numberListInput) apply(h *Handler, l *models.NumberList) error {
	in.Name, in.SourceURL = strings.TrimSpace(in.Name), strings.TrimSpace(in.SourceURL)
	in.HeaderName, in.Description = strings.TrimSpace(in.HeaderName), strings.TrimSpace(in.Description)
	if in.Name == "" || len(in.Name) > 80 {
		return errors.New("Give the list a name, up to 80 characters")
	}
	if len(in.Description) > 200 {
		return errors.New("The description can have 200 characters")
	}
	if l.TenantID != nil {
		in.Country = models.TenantCountry(h.DB, *l.TenantID).Code
	} else if in.Country == "" {
		in.Country = models.DefaultCountry
	} else if !models.KnownCountry(in.Country) {
		return errors.New("Pick the country the numbers are written for")
	}
	moved := in.SourceURL != l.SourceURL
	if in.SourceURL == "" {
		in.HeaderName, in.EveryMinutes = "", 0
	} else {
		if len(in.SourceURL) > 2000 {
			return errors.New("The address is too long")
		}
		if err := egress.CheckURL(in.SourceURL); err != nil {
			return fmt.Errorf("The address can't be used: %w", err)
		}
		if in.EveryMinutes < numberlists.MinMinutes || in.EveryMinutes > numberlists.MaxMinutes {
			return fmt.Errorf("Lists can be fetched every %d minutes to every %d days", numberlists.MinMinutes, numberlists.MaxMinutes/60/24)
		}
	}
	switch {
	case in.HeaderName == "":
		l.HeaderEnc = ""
	case !headerNameRE.MatchString(in.HeaderName):
		return errors.New("The header's name can have letters, digits and dashes")
	case strings.EqualFold(in.HeaderName, "Host") || strings.EqualFold(in.HeaderName, "Content-Length"):
		return errors.New("That header can't be set")
	case strings.ContainsAny(in.HeaderValue, "\r\n") || len(in.HeaderValue) > 4000:
		return errors.New("The header's value has to be one line")
	case in.HeaderValue != "":
		l.HeaderEnc = models.SealSecret(in.HeaderValue)
	case l.HeaderEnc == "":
		return errors.New("Enter the header's value")
	case moved:
		// Or whoever can edit the list could have it sent to themselves.
		return errors.New("Enter the header's value again to use it with another address")
	}
	if moved || !strings.EqualFold(in.Country, l.Country) {
		l.ETag, l.LastError, l.Shrunk = "", "", 0
	}
	l.Name, l.Description, l.Country = in.Name, in.Description, strings.ToUpper(in.Country)
	l.SourceURL, l.HeaderName, l.EveryMinutes = in.SourceURL, in.HeaderName, in.EveryMinutes
	l.NextCheckAt = nil
	if l.SourceURL != "" {
		next := time.Now().Add(time.Duration(l.EveryMinutes) * time.Minute)
		l.NextCheckAt = &next
	}
	return nil
}

// CreateNumberList: POST /api/number-lists, /api/system/number-lists
func (h *Handler) CreateNumberList(c *fiber.Ctx) error {
	owner := listOwner(c)
	if owner != nil && *owner == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Pick a tenant first"})
	}
	var n int64
	ownedLists(h.DB.Model(&models.NumberList{}), owner).Count(&n)
	if n >= maxNumberLists {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("There can be %d number lists", maxNumberLists)})
	}
	return h.saveNumberList(c, &models.NumberList{TenantID: owner})
}

// UpdateNumberList: PUT /api/number-lists/:id, /api/system/number-lists/:id
func (h *Handler) UpdateNumberList(c *fiber.Ctx) error {
	l, err := h.numberList(c)
	if l == nil {
		return err
	}
	return h.saveNumberList(c, l)
}

// saveNumberList saves a list, with its numbers if they came along, and
// fetches it if its address is new.
func (h *Handler) saveNumberList(c *fiber.Ctx, l *models.NumberList) error {
	bad := func(err error) error {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	var in numberListInput
	if err := c.BodyParser(&in); err != nil {
		return bad(errors.New("Invalid request payload"))
	}
	before := *l
	if err := in.apply(h, l); err != nil {
		return bad(err)
	}
	var numbers []models.NumberListEntry
	if l.SourceURL == "" {
		var err error
		if strings.TrimSpace(in.Numbers) == "" {
			switch {
			case l.ID == 0:
				return bad(errors.New("Add the list's numbers, or the address to fetch them from"))
			case l.Country != before.Country && l.Entries > 0:
				return bad(errors.New("Add the numbers again: they were read as another country's"))
			}
		} else if len(in.Numbers) > numberlists.MaxBytes {
			return bad(fmt.Errorf("The list is larger than %d MB", numberlists.MaxBytes>>20))
		} else if numbers, err = numberlists.Parse(models.CountryByCode(l.Country), []byte(in.Numbers)); err != nil {
			return bad(fmt.Errorf("The numbers can't be used: %w", err))
		}
	}
	var twin int64
	ownedLists(h.DB.Model(&models.NumberList{}), l.TenantID).Where("LOWER(name) = LOWER(?) AND id <> ?", l.Name, l.ID).Count(&twin)
	if twin > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "There's already a list with that name"})
	}
	status := http.StatusOK
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if l.ID == 0 {
			status = http.StatusCreated
			if err := tx.Create(l).Error; err != nil {
				return err
			}
		} else if err := tx.Model(l).Select("name", "description", "country", "source_url", "header_name", "header_enc", "every_minutes",
			"next_check_at", "etag", "last_error", "shrunk").Updates(l).Error; err != nil {
			return err
		}
		if numbers == nil {
			return nil
		}
		return l.ReplaceNumbers(tx, numbers, "")
	})
	if err != nil {
		h.logError("NUMBERLIST", "Number list not saved", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the number list"})
	}
	if l.SourceURL != "" && (l.SourceURL != before.SourceURL || l.Country != before.Country || l.HeaderEnc != before.HeaderEnc || l.HeaderName != before.HeaderName) {
		numberlists.Refresh(c.UserContext(), h.DB, l, false) // the list says if it didn't work
	}
	h.flushXMLCache()
	return h.sendNumberList(c, status, l)
}

// RefreshNumberList: POST /api/number-lists/:id/refresh. accept takes the
// new list even if it's much shorter.
func (h *Handler) RefreshNumberList(c *fiber.Ctx) error {
	l, err := h.numberList(c)
	if l == nil {
		return err
	}
	var in struct {
		Accept bool `json:"accept"`
	}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&in); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
		}
	}
	if l.SourceURL == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "This list has no address to fetch it from"})
	}
	numberlists.Refresh(c.UserContext(), h.DB, l, in.Accept)
	h.flushXMLCache()
	return h.sendNumberList(c, http.StatusOK, l)
}

// DeleteNumberList: DELETE /api/number-lists/:id
func (h *Handler) DeleteNumberList(c *fiber.Ctx) error {
	l, err := h.numberList(c)
	if l == nil {
		return err
	}
	var used int64
	h.DB.Model(&models.DefaultOutboundRoute{}).Where("number_list_id = ?", l.ID).Count(&used)
	if used > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Routing rules use this list. Take it off them first."})
	}
	if l.TenantID != nil {
		if used := models.CallRulesUsing(h.DB, *l.TenantID, models.CondNumberList, l.ID); len(used) > 0 {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Call handling rules use this list (" + strings.Join(used, ", ") + "). Change them first."})
		}
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		return errors.Join(tx.Where("list_id = ?", l.ID).Delete(&models.NumberListEntry{}).Error,
			tx.Where("kind = ? AND target_id = ?", models.GrantList, l.ID).Delete(&models.RoutingGrant{}).Error,
			tx.Delete(l).Error)
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the number list"})
	}
	h.flushXMLCache()
	return c.JSON(fiber.Map{"message": "Number list deleted"})
}

// NumbersOnList: GET /api/number-lists/:id/numbers?q=. The first 100 rows,
// or with q those with these digits, and the one a call to q goes by.
func (h *Handler) NumbersOnList(c *fiber.Ctx) error {
	l, err := h.numberList(c)
	if l == nil {
		return err
	}
	q := dialPunctuationRE.ReplaceAllString(c.Query("q"), "")
	rows := h.DB.Where("list_id = ?", l.ID)
	out := fiber.Map{}
	if q != "" {
		if !dialableRE.MatchString(q) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter a number, or some of its digits"})
		}
		number := models.CountryByCode(l.Country).ToE164(q)
		hit, err := models.FindOnList(h.DB, l.ID, number)
		if err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't look the number up"})
		}
		if strings.HasPrefix(number, "+") {
			out["number"], out["match"] = number, hit
		}
		rows = rows.Where("prefix LIKE ?", "%"+strings.Trim(q, "+*#")+"%")
	}
	entries := []models.NumberListEntry{}
	if err := rows.Order("prefix, length").Limit(100).Find(&entries).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the numbers"})
	}
	out["data"] = entries
	return c.JSON(out)
}

// listChoices are the number lists a tenant's rules could match: its own,
// and the provider's, marked with those it may use.
func (h *Handler) listChoices(tenantID uint) ([]routeChoice, error) {
	ok, err := models.ListGrants(h.DB, tenantID)
	if err != nil {
		return nil, err
	}
	var lists []models.NumberList
	if err := h.DB.Where("tenant_id IS NULL OR tenant_id = ?", tenantID).Order("name, id").Find(&lists).Error; err != nil {
		return nil, err
	}
	out := []routeChoice{}
	for _, l := range lists {
		own := l.TenantID != nil
		out = append(out, routeChoice{ID: l.ID, Name: l.Name, Description: l.Description, Enabled: l.Entries > 0, Owned: own, Allowed: own || ok[l.ID],
			NamesTrunks: len(l.TrunkNames) > 0})
	}
	return out, nil
}

// applyNumberList checks a rule's number list. picksTrunk says the rule
// itself sends calls to a trunk.
func (h *Handler) applyNumberList(in *outboundRouteInput, r *models.DefaultOutboundRoute, picksTrunk bool) error {
	r.NumberListID, r.NotOnList, r.ListTrunks = nil, false, false
	if in.NumberListID == nil || *in.NumberListID == 0 {
		return nil
	}
	if r.TollAllow == models.TollEmergency {
		return errors.New("Emergency calls can't depend on a number list")
	}
	ok := false
	if r.TenantID == nil {
		var n int64
		h.DB.Model(&models.NumberList{}).Where("id = ? AND tenant_id IS NULL", *in.NumberListID).Count(&n)
		ok = n > 0
	} else {
		lists, err := h.listChoices(*r.TenantID)
		if err != nil {
			return errors.New("Couldn't load the number lists")
		}
		for _, l := range lists {
			ok = ok || (l.ID == *in.NumberListID && l.Allowed)
		}
	}
	if !ok {
		return errors.New("Pick a number list you can use")
	}
	r.NumberListID, r.NotOnList = in.NumberListID, in.NotOnList
	r.ListTrunks = in.ListTrunks && !in.NotOnList && picksTrunk
	return nil
}
