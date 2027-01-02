package handlers

import (
	"bytes"
	"encoding/csv"
	"errors"
	"net/http"
	"strings"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The tenant's shared contacts. Their names show on calls and, once they're
// turned on for phones, in the desk phones' phonebooks.

const contactOrder = "LOWER(COALESCE(NULLIF(display_name, ''), NULLIF(TRIM(COALESCE(first_name, '') || ' ' || COALESCE(last_name, '')), ''), company, '')), id"

// contactsMatching is the tenant's contacts with every word of the search in
// them, and the digits of a number however it is spaced.
func contactsMatching(db *gorm.DB, tenantID uint, search string) *gorm.DB {
	q := db.Model(&models.Contact{}).Where("tenant_id = ? AND COALESCE(status, '') <> 'archived'", tenantID)
	return searchContacts(q, search, []string{"first_name", "last_name", "display_name", "company", "email"}, []string{"phone", "mobile_phone", "phone_alt"})
}

func searchContacts(q *gorm.DB, search string, text, phones []string) *gorm.DB {
	search = strings.TrimSpace(search)
	if search == "" {
		return q
	}
	// A whole number: +1 (604) 555-0199.
	words := strings.Fields(search)
	if models.ValidContactNumber(search) {
		words = []string{search}
	}
	for _, w := range words {
		var conds []string
		var args []any
		like := "%" + likeEscaper.Replace(strings.ToLower(w)) + "%"
		for _, col := range text {
			conds, args = append(conds, "LOWER("+col+") LIKE ? ESCAPE '!'"), append(args, like)
		}
		if digits := callerIDMarks.Replace(strings.TrimPrefix(w, "+")); digits != "" && strings.Trim(digits, "0123456789") == "" {
			for _, col := range phones {
				for _, mark := range []string{" ", "-", ".", "(", ")"} {
					col = "REPLACE(" + col + ", '" + mark + "', '')"
				}
				conds, args = append(conds, col+" LIKE ?"), append(args, "%"+digits+"%")
			}
		}
		q = q.Where("("+strings.Join(conds, " OR ")+")", args...)
	}
	return q
}

// ListContacts: GET /api/contacts, a page at a time.
func (h *Handler) ListContacts(c *fiber.Ctx) error {
	page, limit := c.QueryInt("page", 1), c.QueryInt("limit", 50)
	if page < 1 {
		page = 1
	}
	if limit < 1 || limit > 500 {
		limit = 50
	}
	q := contactsMatching(h.DB, middleware.GetTenantID(c), c.Query("search")).Session(&gorm.Session{})
	var total int64
	contacts := []models.Contact{}
	err := q.Count(&total).Error
	if err == nil {
		err = q.Order(contactOrder).Offset((page - 1) * limit).Limit(limit).Find(&contacts).Error
	}
	if err != nil {
		h.logError("API", "ListContacts: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the contacts"})
	}
	return c.JSON(fiber.Map{"data": contacts, "total": total, "page": page, "limit": limit})
}

func (h *Handler) findContact(c *fiber.Ctx) (*models.Contact, bool) {
	var contact models.Contact
	id, _ := c.ParamsInt("id")
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&contact).Error; err != nil {
		_ = c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Contact not found"})
		return nil, false
	}
	return &contact, true
}

func (h *Handler) GetContact(c *fiber.Ctx) error {
	contact, ok := h.findContact(c)
	if !ok {
		return nil
	}
	return c.JSON(contact)
}

func (h *Handler) saveContact(c *fiber.Ctx, contact *models.Contact, status int) error {
	if err := bindRecord(c, contact); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if msg := contact.Check(); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	contact.TenantID = middleware.GetTenantID(c)
	if err := h.DB.Save(contact).Error; err != nil {
		h.logError("API", "saveContact: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save the contact"})
	}
	return c.Status(status).JSON(contact)
}

func (h *Handler) CreateContact(c *fiber.Ctx) error {
	return h.saveContact(c, &models.Contact{Status: "active"}, http.StatusCreated)
}

func (h *Handler) UpdateContact(c *fiber.Ctx) error {
	contact, ok := h.findContact(c)
	if !ok {
		return nil
	}
	return h.saveContact(c, contact, http.StatusOK)
}

func (h *Handler) DeleteContact(c *fiber.Ctx) error {
	contact, ok := h.findContact(c)
	if !ok {
		return nil
	}
	if err := h.DB.Delete(contact).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the contact"})
	}
	return c.SendStatus(http.StatusNoContent)
}

// DeleteContacts: POST /api/contacts/delete deletes every contact a search
// finds, or all of them with none. count is how many the admin was told it
// would be; if that changed, nothing goes.
func (h *Handler) DeleteContacts(c *fiber.Ctx) error {
	var in struct {
		Search string `json:"search"`
		Count  int64  `json:"count"`
	}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	changed := errors.New("The list changed meanwhile. Nothing was deleted")
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		res := contactsMatching(tx, middleware.GetTenantID(c), in.Search).Delete(&models.Contact{})
		if res.Error == nil && res.RowsAffected != in.Count {
			return changed
		}
		return res.Error
	})
	if errors.Is(err, changed) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": err.Error()})
	}
	if err != nil {
		h.logError("API", "DeleteContacts: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't delete the contacts"})
	}
	return c.JSON(fiber.Map{"deleted": in.Count})
}

// GetContactByPhone: GET /api/contacts/lookup?phone=, however the number is
// written.
func (h *Handler) GetContactByPhone(c *fiber.Ctx) error {
	phone := strings.TrimSpace(c.Query("phone"))
	if phone == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "phone is required"})
	}
	id, err := models.ContactIDByNumber(h.DB, middleware.GetTenantID(c), phone)
	var contact models.Contact
	if err != nil || id == 0 || h.DB.First(&contact, id).Error != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Contact not found"})
	}
	return c.JSON(contact)
}

// ExportContacts: GET /api/contacts/export is a file the import reads back.
func (h *Handler) ExportContacts(c *fiber.Ctx) error {
	var list []models.Contact
	if err := contactsMatching(h.DB, middleware.GetTenantID(c), c.Query("search")).Order(contactOrder).Find(&list).Error; err != nil {
		h.logError("API", "ExportContacts: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't export the contacts"})
	}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	_ = w.Write([]string{"First name", "Last name", "Display name", "Company", "Title", "Phone", "Mobile", "Other phone", "Email", "Notes"})
	for _, x := range list {
		row := []string{x.FirstName, x.LastName, x.DisplayName, x.Company, x.Title, x.Phone, x.MobilePhone, x.PhoneAlt, x.Email, x.Notes}
		for i := range row {
			if i >= 5 && i <= 7 {
				row[i] = csvPhone(row[i])
			} else {
				row[i] = csvCell(row[i])
			}
		}
		_ = w.Write(row)
	}
	w.Flush()
	c.Set("Content-Type", "text/csv; charset=utf-8")
	c.Set("Content-Disposition", "attachment; filename=contacts.csv")
	return c.Send(buf.Bytes())
}

// csvPhone leaves a number as it is, +1 (604) 555-0199 too: with only digits
// and marks in it a spreadsheet has nothing to run.
func csvPhone(v string) string {
	if strings.HasPrefix(v, "+") && models.ValidContactNumber(v) && strings.Trim(v[1:], "0123456789 ().-") == "" {
		return v
	}
	return csvCell(v)
}

// GetPhonebook: GET /api/contacts/phonebook says whether the desk phones
// show the contacts.
func (h *Handler) GetPhonebook(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var t models.Tenant
	if err := h.DB.Select("id", "phonebook_on_phones", "provisioning_enabled").First(&t, tenantID).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Tenant not found"})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"on_phones": t.PhonebookOnPhones, "provisioning": t.ProvisioningEnabled}})
}

// UpdatePhonebook: PUT /api/contacts/phonebook.
func (h *Handler) UpdatePhonebook(c *fiber.Ctx) error {
	var in struct {
		OnPhones *bool `json:"on_phones"`
	}
	if err := c.BodyParser(&in); err != nil || in.OnPhones == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if err := h.DB.Model(&models.Tenant{}).Where("id = ?", middleware.GetTenantID(c)).Update("phonebook_on_phones", *in.OnPhones).Error; err != nil {
		h.logError("API", "UpdatePhonebook: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save that"})
	}
	return h.GetPhonebook(c)
}

// lockTenant makes what follows in the transaction wait for another of its
// kind for the same tenant.
func lockTenant(tx *gorm.DB, tenantID uint) error {
	if tx.Dialector.Name() == "postgres" {
		tx = tx.Clauses(clause.Locking{Strength: "UPDATE"})
	}
	return tx.Select("id").First(&models.Tenant{}, tenantID).Error
}
