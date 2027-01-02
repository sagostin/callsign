package handlers

import (
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/servers"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// The bell at the top of the admin pages: what went wrong lately and may
// need someone. It's read from the records of it, so it's the same after a
// reload, on every server and for an admin who wasn't signed in. Something
// put right (a fax sent again, a server back) leaves by itself.

const (
	bellDays = 7
	bellMax  = 30
)

type bellAlert struct {
	ID      string    `json:"id"`
	Kind    string    `json:"kind"` // emergency, fax, voicemail, limit, server, backup, queue, trunk, attack
	Title   string    `json:"title"`
	Message string    `json:"message"`
	At      time.Time `json:"at"`
	Link    string    `json:"link"`
	New     bool      `json:"new"`
}

// joinText puts the parts there are on one line.
func joinText(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}

// alertAreas are the areas of a tenant's alerts that last.
var alertAreas = map[string][]models.AdminArea{
	models.AlertQueueWait:  {models.AreaInbound, models.AreaLive},
	models.AlertQueueShare: {models.AreaInbound, models.AreaLive},
	models.AlertTrunk:      {models.AreaOutbound},
	models.AlertGuessing:   {models.AreaExtensions},
}

// lasting is an alert that is shown until it's over.
func lasting(a models.Alert) bellAlert {
	kind, _, _ := strings.Cut(a.Kind, "_")
	return bellAlert{ID: fmt.Sprintf("alert-%d", a.ID), Kind: kind, At: *a.RaisedAt, Title: a.Title, Message: a.Text, Link: a.Link}
}

// tenantBell is a tenant's alerts since from, of the areas can names.
func tenantBell(db *gorm.DB, tenantID uint, from time.Time, can func(models.AdminArea) bool) (out []bellAlert, err error) {
	if can(models.AreaSettings) {
		var calls []models.EmergencyCall
		if err := db.Where("tenant_id = ? AND started_at > ? AND number <> ?", tenantID, from, models.EmergencyTestNumber).
			Order("started_at DESC").Limit(bellMax).Find(&calls).Error; err != nil {
			return nil, err
		}
		for _, e := range calls {
			who := e.Extension
			if e.CallerName != "" {
				who = e.CallerName + " (" + e.Extension + ")"
			}
			out = append(out, bellAlert{ID: fmt.Sprintf("emergency-%d", e.ID), Kind: "emergency", At: e.StartedAt,
				Title: "Emergency call to " + e.Number, Message: joinText(who, e.LocationName), Link: "/admin/locations"})
		}
	}
	if can(models.AreaVoicemail) {
		var missed []models.OnCallAlert
		if err := db.Where("tenant_id = ? AND status = ? AND closed_at > ?", tenantID, models.OnCallMissed, from).
			Order("closed_at DESC").Limit(bellMax).Find(&missed).Error; err != nil {
			return nil, err
		}
		for _, a := range missed {
			name := a.FromName
			if name == a.From {
				name = ""
			}
			out = append(out, bellAlert{ID: fmt.Sprintf("voicemail-%d", a.ID), Kind: "voicemail", At: *a.ClosedAt,
				Title: "Nobody on call took a voicemail", Message: joinText(a.MailboxName, "From "+strings.TrimSpace(name+" "+a.From)),
				Link: "/admin/voicemail-manager?tab=oncall"})
		}
	}
	open, err := models.OpenAlerts(db, tenantID)
	if err != nil {
		return nil, err
	}
	for _, a := range open {
		if slices.ContainsFunc(alertAreas[a.Kind], can) {
			out = append(out, lasting(a))
		}
	}
	if can(models.AreaOutbound) {
		var hits []models.CallLimitHit
		if err := db.Where("tenant_id = ? AND at > ? AND cleared_at IS NULL", tenantID, from).Order("at DESC").Limit(bellMax).Find(&hits).Error; err != nil {
			return nil, err
		}
		for i := range hits {
			out = append(out, limitAlert(db, &hits[i], "", "/admin/call-limits"))
		}
	}
	if can(models.AreaFax) {
		var jobs []models.FaxJob
		if err := db.Where("tenant_id = ? AND direction = ? AND status = ? AND completed_at > ?", tenantID, "outbound", models.FaxStatusFailed, from).
			Order("completed_at DESC").Limit(bellMax).Find(&jobs).Error; err != nil {
			return nil, err
		}
		for _, j := range jobs {
			link := "/admin/fax?tab=sent"
			if j.FaxBoxID != nil {
				link += fmt.Sprintf("&box=%d", *j.FaxBoxID)
			}
			out = append(out, bellAlert{ID: fmt.Sprintf("fax-%d", j.ID), Kind: "fax", At: *j.CompletedAt,
				Title: "Fax to " + j.CalleeNumber + " not sent", Message: j.LastError, Link: link})
		}
	}
	return out, nil
}

// systemBell is what system admins should know of: trouble with the servers,
// trunks and attacks for as long as it lasts, and backups that failed since from.
func systemBell(db *gorm.DB, from, now time.Time) (out []bellAlert, err error) {
	var trouble []models.ServerAlert
	if err := db.Where("since <= ?", now.Add(-servers.AlertAfter)).Find(&trouble).Error; err != nil {
		return nil, err
	}
	for _, a := range trouble {
		out = append(out, bellAlert{ID: fmt.Sprintf("server-%s-%d", a.Name, a.Since.Unix()), Kind: "server",
			At: a.Since.Add(servers.AlertAfter), Title: "Trouble with the servers", Message: a.Text, Link: "/system/infrastructure"})
	}
	open, err := models.OpenAlerts(db, 0)
	if err != nil {
		return nil, err
	}
	for _, a := range open {
		out = append(out, lasting(a))
	}
	// Limits of the provider's that a tenant reached.
	var hits []models.CallLimitHit
	if err := db.Where("provider = ? AND at > ? AND cleared_at IS NULL", true, from).Order("at DESC").Limit(bellMax).Find(&hits).Error; err != nil {
		return nil, err
	}
	for i := range hits {
		var t models.Tenant
		db.Select("name").Limit(1).Find(&t, hits[i].TenantID)
		out = append(out, limitAlert(db, &hits[i], t.Name, "/system/call-limits"))
	}
	var backups []models.Backup
	if err := db.Where("created_at > ? AND (status = ? OR offsite_status = ?)", from, models.BackupFailed, "failed").
		Order("created_at DESC").Limit(bellMax).Find(&backups).Error; err != nil {
		return nil, err
	}
	for _, b := range backups {
		a := bellAlert{ID: fmt.Sprintf("backup-%d", b.ID), Kind: "backup", Title: "A backup failed", Message: b.Error, At: b.CreatedAt, Link: "/system/backups"}
		if b.Status != models.BackupFailed {
			a.ID, a.Title, a.Message = a.ID+"-offsite", "A backup couldn't be copied off this server", b.OffsiteError
		}
		if b.FinishedAt != nil {
			a.At = *b.FinishedAt
		}
		out = append(out, a)
	}
	return out, nil
}

// limitAlert tells of a call limit that was reached.
func limitAlert(db *gorm.DB, hit *models.CallLimitHit, tenant, link string) bellAlert {
	title := "Call limit reached"
	if hit.Action == models.LimitStop {
		title = "Calls stopped at a limit"
	}
	return bellAlert{ID: fmt.Sprintf("limit-%d", hit.ID), Kind: "limit", At: hit.At, Title: title,
		Message: joinText(tenant, hit.Text(db)), Link: link}
}

// bellScope is the tenant a bell request is about, 0 for the system's own.
func bellScope(c *fiber.Ctx) uint {
	if strings.HasPrefix(c.Path(), "/api/system/") {
		return 0
	}
	return middleware.GetTenantID(c)
}

// GetBell lists the alerts, newest first, with those the admin hasn't seen
// marked new.
func (h *Handler) GetBell(c *fiber.Ctx) error {
	now := time.Now()
	from := now.AddDate(0, 0, -bellDays)
	tenantID := bellScope(c)
	var list []bellAlert
	var err error
	if tenantID == 0 {
		list, err = systemBell(h.DB, from, now)
	} else {
		list, err = tenantBell(h.DB, tenantID, from, func(a models.AdminArea) bool { return middleware.CanAdmin(c, a, models.AccessView) })
	}
	if err != nil {
		h.logError("BELL", "GetBell: failed to read alerts", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to read the alerts"})
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].At.After(list[j].At) })
	if len(list) > bellMax {
		list = list[:bellMax]
	}
	var seen models.BellSeen
	h.DB.Where("user_id = ? AND tenant_id = ?", middleware.GetUserID(c), tenantID).Limit(1).Find(&seen)
	for i := range list {
		list[i].New = list[i].At.After(seen.SeenAt)
	}
	if list == nil {
		list = []bellAlert{}
	}
	return c.JSON(fiber.Map{"data": list})
}

// SeeBell marks the alerts up to a time as seen: that of the newest one
// shown, so one that came in since stays new.
func (h *Handler) SeeBell(c *fiber.Ctx) error {
	var req struct {
		At time.Time `json:"at"`
	}
	if err := c.BodyParser(&req); err != nil || req.At.IsZero() {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request"})
	}
	if now := time.Now(); req.At.After(now) {
		req.At = now
	}
	row := models.BellSeen{UserID: middleware.GetUserID(c), TenantID: bellScope(c), SeenAt: req.At}
	if err := h.DB.Clauses(clause.OnConflict{
		Columns:   []clause.Column{{Name: "user_id"}, {Name: "tenant_id"}},
		DoUpdates: clause.AssignmentColumns([]string{"seen_at"}),
		// Another window may have seen more.
		Where: clause.Where{Exprs: []clause.Expression{gorm.Expr("bell_seens.seen_at < excluded.seen_at")}},
	}).Create(&row).Error; err != nil {
		h.logError("BELL", "SeeBell: failed to save", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save"})
	}
	return c.JSON(fiber.Map{"message": "Seen"})
}
