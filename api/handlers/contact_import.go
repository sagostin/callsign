package handlers

import (
	"fmt"
	"net/http"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// Shared contacts from a file. A line goes with the contact that has its
// number, so the same file can be sent again. Contact lists are rarely tidy:
// a line that can't go in is left out and named, and the rest goes in.

const maxContactRows = 5000

// contactColumns take the names address books and spreadsheets export. Where
// two columns are for the same thing, the first is used.
var contactColumns = map[string]string{
	"name": "display", "displayname": "display", "fullname": "display", "fileas": "display", "contact": "display", "contactname": "display",
	"firstname": "first", "first": "first", "givenname": "first",
	"lastname": "last", "last": "last", "surname": "last", "familyname": "last",
	"company": "company", "companyname": "company", "organization": "company", "organisation": "company", "organizationname": "company", "business": "company",
	"title": "title", "jobtitle": "title", "organizationtitle": "title",
	"phone": "phone", "phonenumber": "phone", "number": "phone", "telephone": "phone", "tel": "phone", "work": "phone", "workphone": "phone",
	"businessphone": "phone", "office": "phone", "officephone": "phone", "phone1value": "phone", "mainphone": "phone", "primaryphone": "phone",
	"mobile": "mobile", "mobilephone": "mobile", "mobilenumber": "mobile", "cell": "mobile", "cellphone": "mobile", "phone2value": "mobile",
	"otherphone": "other", "other": "other", "home": "other", "homephone": "other", "phone2": "other", "businessphone2": "other", "phone3value": "other", "altphone": "other",
	"email": "email", "emailaddress": "email", "mail": "email", "email1value": "email",
	"notes": "notes", "note": "notes", "comments": "notes",
}

const (
	contactAdd    = "add"
	contactChange = "change"
	contactSame   = "same"
	contactSkip   = "skip"
)

type contactRow struct {
	Line    int      `json:"line"`
	Action  string   `json:"action"`
	Name    string   `json:"name"`
	Company string   `json:"company"`
	Numbers []string `json:"numbers"`
	Email   string   `json:"email"`
	Notes   []string `json:"notes"` // why it's left out, or what else to know

	in, to models.Contact // as the file has it, and as it will be
	keys   []string
}

type contactPlan struct {
	Rows     []*contactRow `json:"rows"`
	Problems []string      `json:"problems"` // with the whole file
	Notes    []string      `json:"notes"`
	Add      int           `json:"add"`
	Change   int           `json:"change"`
	Same     int           `json:"same"`
	Skip     int           `json:"skip"`
	Done     bool          `json:"done"`
}

func (r *contactRow) note(format string, a ...any) {
	r.Notes = append(r.Notes, fmt.Sprintf(format, a...))
}

// unquoted takes off the ' an export puts before text a spreadsheet would run.
func unquoted(s string) string {
	if len(s) > 1 && s[0] == '\'' && strings.ContainsRune("=+-@", rune(s[1])) {
		return s[1:]
	}
	return s
}

// planContacts works out what a file would do. It changes nothing.
func planContacts(db *gorm.DB, tenantID uint, text string) (*contactPlan, error) {
	p := &contactPlan{Rows: []*contactRow{}, Problems: []string{}, Notes: []string{}}
	cells, lines, unused, err := readTable(text, tableShape{columns: contactColumns, max: maxContactRows, firstWins: true,
		needs: func(has map[string]bool) string {
			if !has["display"] && !has["first"] && !has["last"] && !has["company"] {
				return "The first line has to name the columns, and one of them has to be a name or a company"
			}
			if !has["phone"] && !has["mobile"] && !has["other"] && !has["email"] {
				return "The file needs a column with phone numbers or email addresses, such as Phone"
			}
			return ""
		}})
	if err != nil {
		p.Problems = append(p.Problems, err.Error())
		return p, nil
	}
	if len(unused) > 12 {
		unused = append(unused[:12:12], fmt.Sprintf("and %d more", len(unused)-12))
	}
	if len(unused) > 0 {
		p.Notes = append(p.Notes, "Columns that aren't used: "+strings.Join(unused, ", "))
	}

	country := models.TenantCountry(db, tenantID)
	var there []models.Contact
	if err := db.Where("tenant_id = ? AND COALESCE(status, '') <> 'archived'", tenantID).Order("id").Find(&there).Error; err != nil {
		return nil, err
	}
	// The contacts that have a number. An email is for those with none.
	byKey := map[string][]*models.Contact{}
	for i := range there {
		for _, k := range contactKeys(country, &there[i]) {
			byKey[k] = append(byKey[k], &there[i])
		}
	}

	for i, cell := range cells {
		for k, v := range cell {
			cell[k] = unquoted(v)
		}
		r := &contactRow{Line: lines[i], Numbers: []string{}, Notes: []string{}}
		p.Rows = append(p.Rows, r)
		r.in = models.Contact{TenantID: tenantID, Status: "active", FirstName: cell["first"], LastName: cell["last"], DisplayName: cell["display"],
			Company: cell["company"], Title: cell["title"], Phone: cell["phone"], MobilePhone: cell["mobile"], PhoneAlt: cell["other"],
			Email: cell["email"], Notes: cell["notes"]}
		c := &r.in
		if c.DisplayName == strings.TrimSpace(c.FirstName+" "+c.LastName) {
			c.DisplayName = ""
		}
		for _, n := range []*string{&c.Phone, &c.MobilePhone, &c.PhoneAlt} {
			if *n != "" && !models.ValidContactNumber(*n) {
				r.note("%q isn't a phone number, so it's left out", *n)
				*n = ""
			}
		}
		if c.Email != "" && !models.ValidContactEmail(c.Email) {
			r.note("%q isn't an email address, so it's left out", c.Email)
			c.Email = ""
		}
		if msg := c.Check(); msg != "" {
			switch msg {
			case "Add a name or a company":
				msg = "It has no name or company"
			case "Add a phone number or an email address":
				msg = "It has no phone number or email address"
			}
			r.Action = contactSkip
			r.Notes = append(r.Notes, msg)
		}
		r.keys = contactKeys(country, c)
		r.show(c)
	}

	// A contact with the same number and name first, so people who share a
	// number aren't taken for each other.
	taken, earlier := map[uint]bool{}, map[string]int{}
	match := func(r *contactRow, named bool) *models.Contact {
		for _, k := range r.keys {
			for _, c := range byKey[k] {
				if !taken[c.ID] && (!named || strings.EqualFold(c.Label(), r.in.Label())) {
					return c
				}
			}
		}
		return nil
	}
	for _, r := range p.Rows {
		if r.Action == contactSkip {
			continue
		}
		name := strings.ToLower(r.in.Label())
		for _, k := range r.keys {
			if at := earlier[k+"\n"+name]; at > 0 {
				r.Action = contactSkip
				r.note("It is on line %d too", at)
				break
			}
		}
		if r.Action == contactSkip {
			continue
		}
		for _, k := range r.keys {
			earlier[k+"\n"+name] = r.Line
		}
		if c := match(r, true); c != nil {
			taken[c.ID] = true
			r.change(c)
		}
	}
	for _, r := range p.Rows {
		if r.Action == "" {
			if c := match(r, false); c != nil {
				taken[c.ID] = true
				r.change(c)
				if r.to.Label() != c.Label() {
					r.note("Now called %s", c.Label())
				}
			} else {
				r.Action, r.to = contactAdd, r.in
			}
		}
		switch r.Action {
		case contactAdd:
			p.Add++
		case contactChange:
			p.Change++
		case contactSame:
			p.Same++
		default:
			p.Skip++
		}
	}
	return p, nil
}

func contactKeys(country models.Country, c *models.Contact) (keys []string) {
	for _, n := range c.Numbers() {
		if k := models.ContactNumberKey(country, n); k != "" {
			keys = append(keys, k)
		}
	}
	if len(keys) == 0 && c.Email != "" {
		keys = append(keys, strings.ToLower(c.Email))
	}
	return keys
}

func (r *contactRow) show(c *models.Contact) {
	r.Name, r.Company, r.Email, r.Numbers = c.Label(), c.Company, c.Email, []string{}
	for _, n := range c.Numbers() {
		if n != "" {
			r.Numbers = append(r.Numbers, n)
		}
	}
}

// change puts what the file has into the contact. What the file leaves empty
// stays as it is.
func (r *contactRow) change(c *models.Contact) {
	r.to, r.Action = *c, contactSame
	named := r.in.FirstName+r.in.LastName+r.in.DisplayName != ""
	for _, f := range []struct {
		to *string
		in string
	}{{&r.to.FirstName, r.in.FirstName}, {&r.to.LastName, r.in.LastName}, {&r.to.DisplayName, r.in.DisplayName}, {&r.to.Company, r.in.Company},
		{&r.to.Title, r.in.Title}, {&r.to.Phone, r.in.Phone}, {&r.to.MobilePhone, r.in.MobilePhone}, {&r.to.PhoneAlt, r.in.PhoneAlt},
		{&r.to.Email, r.in.Email}, {&r.to.Notes, r.in.Notes}} {
		if f.in != "" && f.in != *f.to {
			*f.to, r.Action = f.in, contactChange
		}
	}
	// A new first and last name replace the name shown before.
	if named && r.in.DisplayName == "" && r.to.DisplayName != "" && r.Action == contactChange && r.to.Label() != r.in.Label() {
		r.to.DisplayName = ""
	}
	r.show(&r.to)
}

func (p *contactPlan) apply(tx *gorm.DB) error {
	var add []models.Contact
	for _, r := range p.Rows {
		switch r.Action {
		case contactAdd:
			add = append(add, r.to)
		case contactChange:
			if err := tx.Save(&r.to).Error; err != nil {
				return fmt.Errorf("line %d: %w", r.Line, err)
			}
		}
	}
	if len(add) == 0 {
		return nil
	}
	return tx.CreateInBatches(add, 200).Error
}

// contactFile is the file. Its name keeps a whole address book out of the
// audit log.
type contactFile struct {
	Text string `json:"secret_text"`
}

// CheckContactImport: POST /api/contacts/import/check says what a file would
// do.
func (h *Handler) CheckContactImport(c *fiber.Ctx) error {
	var in contactFile
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	p, err := planContacts(h.DB, middleware.GetTenantID(c), in.Text)
	if err != nil {
		h.logError("API", "CheckContactImport: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The file couldn't be checked"})
	}
	return c.JSON(fiber.Map{"data": p})
}

// ImportContacts: POST /api/contacts/import.
func (h *Handler) ImportContacts(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in contactFile
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	var p *contactPlan
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		err := lockTenant(tx, tenantID)
		if err == nil {
			p, err = planContacts(tx, tenantID, in.Text)
		}
		if err == nil && len(p.Problems) == 0 {
			err = p.apply(tx)
		}
		return err
	})
	if err != nil {
		h.logError("API", "ImportContacts: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The file couldn't be imported. Nothing was saved"})
	}
	if len(p.Problems) > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Nothing was saved. " + p.Problems[0], "data": p})
	}
	p.Done = true
	return c.JSON(fiber.Map{"data": p})
}
