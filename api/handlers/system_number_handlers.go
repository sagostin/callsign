package handlers

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"callsign/models"
	"callsign/services/messaging"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// The provider's register of every number (models/numbers.go).

// systemNumbers loads register rows with what the page shows of each.
func (h *Handler) systemNumbers(q *gorm.DB) ([]models.SystemNumber, error) {
	rows := []models.SystemNumber{}
	if err := q.Preload("Tenant", func(db *gorm.DB) *gorm.DB { return db.Select("id", "name", "domain", "enabled") }).
		Preload("NumberGroup").Preload("Destination").Order("phone_number").Find(&rows).Error; err != nil {
		return nil, err
	}
	dups, err := models.DuplicateNumbers(h.DB, rows)
	if err != nil {
		return nil, err
	}
	var trunks []models.Gateway
	if err := h.DB.Select("id", "gateway_name").Find(&trunks).Error; err != nil {
		return nil, err
	}
	names, tenants := map[uint]string{}, map[uint]string{}
	for _, t := range trunks {
		names[t.ID] = t.GatewayName
	}
	if len(dups) > 0 {
		var list []models.Tenant
		if err := h.DB.Select("id", "name").Find(&list).Error; err != nil {
			return nil, err
		}
		for _, t := range list {
			tenants[t.ID] = t.Name
		}
	}
	for i := range rows {
		n := &rows[i]
		if d := n.Destination; d != nil && d.OwnTrunkID != nil {
			n.OwnTrunkID, n.Trunk = d.OwnTrunkID, names[*d.OwnTrunkID]
		} else if n.GatewayID != nil {
			n.Trunk = names[*n.GatewayID]
		}
		for _, t := range dups[n.ID] {
			n.Also = append(n.Also, tenants[t])
		}
	}
	return rows, nil
}

func (h *Handler) numberError(c *fiber.Ctx, where string, err error) error {
	h.logError("ROUTING", where+": "+err.Error(), h.reqFields(c, nil))
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The number couldn't be saved or loaded. Try again."})
}

// syncNumbers brings the register up to date after a tenant's numbers
// changed. Listing it does so too, so a failure is only logged.
func (h *Handler) syncNumbers(c *fiber.Ctx) {
	if err := models.SyncNumbers(h.DB); err != nil {
		h.logError("ROUTING", "SyncNumbers: "+err.Error(), h.reqFields(c, nil))
	}
}

func (h *Handler) sendSystemNumber(c *fiber.Ctx, status int, id uint) error {
	rows, err := h.systemNumbers(h.DB.Where("id = ?", id))
	if err != nil {
		return h.numberError(c, "sendSystemNumber", err)
	}
	if len(rows) == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found"})
	}
	return c.Status(status).JSON(fiber.Map{"data": rows[0]})
}

// systemNumber finds the :id row, up to date, or answers why not (nil).
func (h *Handler) systemNumber(c *fiber.Ctx) (*models.SystemNumber, error) {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	if err != nil {
		return nil, c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid number ID"})
	}
	if err := models.SyncNumbers(h.DB); err != nil {
		return nil, h.numberError(c, "SyncNumbers", err)
	}
	var n models.SystemNumber
	if h.DB.First(&n, id).Error != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Number not found"})
	}
	return &n, nil
}

// ListSystemNumbers: GET /api/system/numbers. Every number on the server:
// the tenants' and the spare ones. Filters: status, tenant_id, group_id.
func (h *Handler) ListSystemNumbers(c *fiber.Ctx) error {
	if err := models.SyncNumbers(h.DB); err != nil {
		return h.numberError(c, "SyncNumbers", err)
	}
	q := h.DB.Session(&gorm.Session{})
	for param, column := range map[string]string{"status": "status", "tenant_id": "tenant_id", "group_id": "number_group_id"} {
		if v := c.Query(param); v != "" {
			q = q.Where(column+" = ?", v)
		}
	}
	rows, err := h.systemNumbers(q)
	if err != nil {
		return h.numberError(c, "ListSystemNumbers", err)
	}
	return c.JSON(fiber.Map{"data": rows})
}

func (h *Handler) GetSystemNumber(c *fiber.Ctx) error {
	n, err := h.systemNumber(c)
	if n == nil {
		return err
	}
	return h.sendSystemNumber(c, http.StatusOK, n.ID)
}

// checkSystemNumber is why a register row can't be saved, "" if it can.
func (h *Handler) checkSystemNumber(n *models.SystemNumber) string {
	switch n.Status {
	case models.NumberStatusAvailable, models.NumberStatusAssigned, models.NumberStatusReserved, models.NumberStatusPorting:
	default:
		return "The status is available, reserved or porting"
	}
	if n.GatewayID != nil {
		var count int64
		h.DB.Model(&models.Gateway{}).Where("id = ? AND by_tenant = ?", *n.GatewayID, false).Count(&count)
		if count == 0 {
			return "That trunk isn't one of yours"
		}
	}
	if n.TenantID != nil {
		var count int64
		h.DB.Model(&models.Tenant{}).Where("id = ?", *n.TenantID).Count(&count)
		if count == 0 {
			return "Tenant not found"
		}
	}
	return ""
}

// checkHandover is why a number can't be on this trunk of a tenant's own, ""
// if it can.
func (h *Handler) checkHandover(trunkID, tenantID *uint) (int, string) {
	if trunkID == nil {
		return 0, ""
	}
	if tenantID == nil {
		return http.StatusBadRequest, "Pick the tenant whose trunk it is"
	}
	limit, err := models.OwnTrunkLimit(h.DB, *tenantID)
	if err != nil {
		return http.StatusInternalServerError, "Couldn't check the trunk"
	}
	if limit == 0 {
		return http.StatusBadRequest, "This tenant isn't allowed trunks of its own. Change that under Tenants → Call Routing."
	}
	if code, msg := h.checkOwnTrunk(*trunkID, *tenantID); msg != "" {
		if code == http.StatusBadRequest {
			msg = "That trunk isn't this tenant's own"
		}
		return code, msg
	}
	return 0, ""
}

// CreateSystemNumber: POST /api/system/numbers. With a tenant_id the tenant
// has it at once, on its own trunk with an own_trunk_id.
func (h *Handler) CreateSystemNumber(c *fiber.Ctx) error {
	in := models.SystemNumber{Status: models.NumberStatusAvailable}
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	// Read as the tenant's country writes numbers when it's given to one
	country := models.CountryByCode(models.DefaultCountry)
	if in.TenantID != nil {
		country = models.TenantCountry(h.DB, *in.TenantID)
	}
	n := models.SystemNumber{
		PhoneNumber: normalizeToE164In(strings.TrimSpace(in.PhoneNumber), country), CallerIDName: in.CallerIDName,
		Description: strings.TrimSpace(in.Description), NumberGroupID: in.NumberGroupID, GatewayID: in.GatewayID,
		SMSEnabled: in.SMSEnabled, MMSEnabled: in.MMSEnabled, FaxEnabled: in.FaxEnabled, E911Eligible: in.E911Eligible,
		TenantID: in.TenantID, Status: in.Status, Enabled: true,
	}
	if n.Status == "" || n.Status == models.NumberStatusAssigned {
		n.Status = models.NumberStatusAvailable
	}
	if digits := strings.TrimPrefix(n.PhoneNumber, "+"); digits == n.PhoneNumber || len(digits) < 7 || len(digits) > 15 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Enter the phone number, with + and the country code"})
	}
	if msg := h.checkSystemNumber(&n); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if code, msg := h.checkHandover(in.OwnTrunkID, n.TenantID); msg != "" {
		return c.Status(code).JSON(fiber.Map{"error": msg})
	}
	if in.OwnTrunkID != nil {
		n.GatewayID = nil
	}
	if err := models.SyncNumbers(h.DB); err != nil {
		return h.numberError(c, "SyncNumbers", err)
	}
	tenantID := n.TenantID
	n.TenantID = nil
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		held, err := models.NumberHolders(tx, n.PhoneNumber)
		if err != nil {
			return err
		}
		if len(held) > 0 {
			return gorm.ErrDuplicatedKey
		}
		if err := tx.Create(&n).Error; err != nil {
			return err
		}
		return giveNumber(tx, &n, tenantID, in.OwnTrunkID)
	})
	if errors.Is(err, gorm.ErrDuplicatedKey) || models.IsTaken(err) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "That number is already on the system"})
	}
	if err != nil {
		return h.numberError(c, "CreateSystemNumber", err)
	}
	h.reloadXML()
	return h.sendSystemNumber(c, http.StatusCreated, n.ID)
}

// UpdateSystemNumber: PUT /api/system/numbers/:id. Fields left out stay as
// they are. A tenant_id gives the number to that tenant, and null takes it
// back. An own_trunk_id hands it to that trunk of the tenant's own, and null
// brings it back to the provider's; where it rings stays. The number itself
// doesn't change.
func (h *Handler) UpdateSystemNumber(c *fiber.Ctx) error {
	n, err := h.systemNumber(c)
	if n == nil {
		return err
	}
	if n.DestinationID != nil {
		var d models.Destination
		if err := h.DB.Select("id", "own_trunk_id").First(&d, *n.DestinationID).Error; err != nil {
			return h.numberError(c, "UpdateSystemNumber", err)
		}
		n.OwnTrunkID = d.OwnTrunkID
	}
	was := *n
	if err := bindRecord(c, n); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	n.ID, n.PhoneNumber, n.DestinationID, n.ByTenant = was.ID, was.PhoneNumber, was.DestinationID, was.ByTenant
	if n.Status == "" {
		n.Status = was.Status
	}
	// bindRecord leaves the tenant alone; here it may change.
	tenantID := was.TenantID
	var body map[string]json.RawMessage
	if json.Unmarshal(c.Body(), &body) == nil && body["tenant_id"] != nil {
		tenantID = nil
		if err := json.Unmarshal(body["tenant_id"], &tenantID); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Pick a tenant"})
		}
	}
	n.TenantID = tenantID
	if msg := h.checkSystemNumber(n); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	moved := !sameID(tenantID, was.TenantID)
	if moved && body["own_trunk_id"] == nil {
		n.OwnTrunkID = nil // the trunk of whoever had it
	}
	handed := !sameID(n.OwnTrunkID, was.OwnTrunkID)
	if moved || handed {
		if code, msg := h.checkHandover(n.OwnTrunkID, tenantID); msg != "" {
			return c.Status(code).JSON(fiber.Map{"error": msg})
		}
	}
	if n.OwnTrunkID != nil {
		n.GatewayID = nil
	}
	n.TenantID = was.TenantID
	// What the page calls the status follows from who has the number.
	if tenantID == nil && n.Status == models.NumberStatusAssigned {
		n.Status = models.NumberStatusAvailable
	} else if tenantID != nil && n.Status == models.NumberStatusAvailable {
		n.Status = models.NumberStatusAssigned
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Omit("Tenant", "NumberGroup", "Destination", "MessagingNumber").Save(n).Error; err != nil {
			return err
		}
		if !moved && !handed {
			return nil
		}
		return giveNumber(tx, n, tenantID, n.OwnTrunkID)
	})
	if err != nil {
		return h.numberError(c, "UpdateSystemNumber", err)
	}
	if moved || handed {
		h.reloadXML()
	}
	return h.sendSystemNumber(c, http.StatusOK, n.ID)
}

func sameID(a, b *uint) bool { return a == b || a != nil && b != nil && *a == *b }

// giveNumber gives a number to a tenant, or to none (nil), on the provider's
// trunks or on one of the tenant's own. Whoever else had it loses its entry:
// where it rang, its rules and its texting settings.
func giveNumber(tx *gorm.DB, n *models.SystemNumber, tenantID, ownTrunkID *uint) error {
	held, err := models.NumberHolders(tx, n.PhoneNumber)
	if err != nil {
		return err
	}
	var keep *models.Destination
	for i := range held {
		d := &held[i]
		if tenantID != nil && d.TenantID == *tenantID && keep == nil {
			keep = d
			continue
		}
		if err := tx.Where("destination_id = ?", d.ID).Delete(&models.SMSNumberAssignment{}).Error; err != nil {
			return err
		}
		if err := tx.Delete(d).Error; err != nil {
			return err
		}
	}
	// Texts go where the number goes.
	var text []models.MessagingNumber
	if err := tx.Where("phone_number IN ?", messaging.NumberCandidates(n.PhoneNumber)).Find(&text).Error; err != nil {
		return err
	}
	if keep == nil && tenantID != nil {
		d := models.NewNumberEntry(n, *tenantID)
		if err := tx.Create(&d).Error; err != nil {
			return err
		}
		keep = &d
	}
	for i := range text {
		t := text[i]
		if t.TenantID == nil || tenantID != nil && *t.TenantID == *tenantID {
			continue
		}
		t.TenantID, t.ExtensionID = tenantID, nil
		if err := tx.Model(&text[i]).Updates(map[string]interface{}{"tenant_id": tenantID, "extension_id": nil}).Error; err != nil {
			return err
		}
		if err := messaging.SyncNumber(tx, nil, &t); err != nil {
			return err
		}
	}
	status := n.Status
	set := map[string]interface{}{"tenant_id": nil, "destination_id": nil, "by_tenant": false}
	if keep != nil {
		if !sameID(keep.OwnTrunkID, ownTrunkID) {
			if err := tx.Model(keep).Update("own_trunk_id", ownTrunkID).Error; err != nil {
				return err
			}
		}
		set["tenant_id"], set["destination_id"], set["by_tenant"] = *tenantID, keep.ID, ownTrunkID != nil
		if status == models.NumberStatusAvailable {
			status = models.NumberStatusAssigned
		}
	} else if status == models.NumberStatusAssigned {
		status = models.NumberStatusAvailable
	}
	set["status"] = status
	if err := tx.Model(n).Updates(set).Error; err != nil {
		return err
	}
	loc := tx.Model(&models.Location{}).Where("system_number_id = ?", n.ID)
	if tenantID != nil {
		loc = loc.Where("tenant_id <> ?", *tenantID)
	}
	return loc.Update("system_number_id", nil).Error
}

// AssignNumberToTenant: POST /api/system/numbers/:id/assign
func (h *Handler) AssignNumberToTenant(c *fiber.Ctx) error {
	var in struct {
		TenantID uint `json:"tenant_id"`
	}
	if err := c.BodyParser(&in); err != nil || in.TenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Pick a tenant"})
	}
	var tenants int64
	if h.DB.Model(&models.Tenant{}).Where("id = ?", in.TenantID).Count(&tenants); tenants == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Tenant not found"})
	}
	return h.moveNumber(c, &in.TenantID)
}

// UnassignNumber: POST /api/system/numbers/:id/unassign
func (h *Handler) UnassignNumber(c *fiber.Ctx) error { return h.moveNumber(c, nil) }

func (h *Handler) moveNumber(c *fiber.Ctx, tenantID *uint) error {
	n, err := h.systemNumber(c)
	if n == nil {
		return err
	}
	if tenantID == nil && n.TenantID == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "No tenant has this number"})
	}
	if err := h.DB.Transaction(func(tx *gorm.DB) error { return giveNumber(tx, n, tenantID, nil) }); err != nil {
		return h.numberError(c, "moveNumber", err)
	}
	h.reloadXML()
	return h.sendSystemNumber(c, http.StatusOK, n.ID)
}

// DeleteSystemNumber: DELETE /api/system/numbers/:id. The tenant that has it
// loses it too.
func (h *Handler) DeleteSystemNumber(c *fiber.Ctx) error {
	n, err := h.systemNumber(c)
	if n == nil {
		return err
	}
	err = h.DB.Transaction(func(tx *gorm.DB) error {
		if err := giveNumber(tx, n, nil, nil); err != nil {
			return err
		}
		return tx.Delete(n).Error
	})
	if err != nil {
		return h.numberError(c, "DeleteSystemNumber", err)
	}
	h.reloadXML()
	return c.JSON(fiber.Map{"message": "Number deleted"})
}
