package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl/modules/conference"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// ConferenceHandler handles conference control API requests
type ConferenceHandler struct {
	DB      *gorm.DB
	Service *conference.Service
}

// NewConferenceHandler creates a new conference handler
func NewConferenceHandler(db *gorm.DB, svc *conference.Service) *ConferenceHandler {
	return &ConferenceHandler{
		DB:      db,
		Service: svc,
	}
}

// ListConferences returns all conference rooms for a tenant
func (h *ConferenceHandler) ListConferences(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var conferences []models.Conference
	h.DB.Where("tenant_id = ? AND enabled = ?", tenantID, true).Find(&conferences)

	return c.JSON(conferences)
}

// GetConference returns a specific conference
func (h *ConferenceHandler) GetConference(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var conf models.Conference
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).
		Preload("Members").First(&conf).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conference not found"})
	}

	return c.JSON(conf)
}

// CreateConference creates a new conference room
func (h *ConferenceHandler) CreateConference(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var conf models.Conference
	if err := c.BodyParser(&conf); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	conf.TenantID = tenantID
	if resp, blocked := enforceLimit(c, h.DB, tenantID, models.LimitConferences, 1); blocked {
		return resp
	}
	if err := h.DB.Create(&conf).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.Status(http.StatusCreated).JSON(conf)
}

// UpdateConference updates a conference room
func (h *ConferenceHandler) UpdateConference(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var conf models.Conference
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&conf).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conference not found"})
	}

	if err := bindRecord(c, &conf); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	conf.TenantID = tenantID
	h.DB.Save(&conf)
	return c.JSON(conf)
}

// DeleteConference deletes a conference room
func (h *ConferenceHandler) DeleteConference(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	id, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	result := h.DB.Where("id = ? AND tenant_id = ?", id, tenantID).Delete(&models.Conference{})
	if result.RowsAffected == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conference not found"})
	}

	c.Status(http.StatusNoContent)
	return nil
}

// ========== Live Conference Control ==========

var liveConfNameRe = regexp.MustCompile(`^[A-Za-z0-9._\-]+(@[A-Za-z0-9._\-]+)?$`)

// liveConferencePrefix is the conference-name prefix the caller's tenant
// owns: conferences are named "<tenant domain>-<number>". all is true for a
// system admin who has not picked a tenant.
func (h *ConferenceHandler) liveConferencePrefix(c *fiber.Ctx) (prefix string, all bool) {
	tenantID := middleware.GetTenantID(c)
	if middleware.GetRole(c) == models.RoleSystemAdmin && tenantID == 0 {
		return "", true
	}
	var t models.Tenant
	if tenantID == 0 || h.DB.Select("domain").First(&t, tenantID).Error != nil || t.Domain == "" {
		return "\x00no-tenant", false
	}
	return t.Domain + "-", false
}

// LiveGuard checks the :name of a live-conference route before it reaches
// an ESL "conference <name> ..." command: the name must be one token (so it
// can't add arguments) and belong to the caller's tenant.
func (h *ConferenceHandler) LiveGuard() fiber.Handler {
	return func(c *fiber.Ctx) error {
		name := c.Params("name")
		if name == "" {
			return c.Next()
		}
		if !liveConfNameRe.MatchString(name) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid conference name"})
		}
		if prefix, all := h.liveConferencePrefix(c); !all && !strings.HasPrefix(name, prefix) {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conference not found"})
		}
		return c.Next()
	}
}

// ListLiveConferences returns active conferences from FreeSWITCH
func (h *ConferenceHandler) ListLiveConferences(c *fiber.Ctx) error {
	if h.Service == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Conference service not available"})
	}

	conferences, err := h.Service.ListLive()
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	if prefix, all := h.liveConferencePrefix(c); !all {
		mine := conferences[:0]
		for _, conf := range conferences {
			if strings.HasPrefix(conf.Name, prefix) {
				mine = append(mine, conf)
			}
		}
		conferences = mine
	}
	if !isTenantAdmin(c) {
		// How many are in a room, not who.
		for i := range conferences {
			conferences[i].Members = nil
		}
	}
	return c.JSON(conferences)
}

// GetLiveConference returns live conference with members
func (h *ConferenceHandler) GetLiveConference(c *fiber.Ctx) error {
	confName := c.Params("name")

	if h.Service == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Conference service not available"})
	}

	info, err := h.Service.GetLiveConference(confName)
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(info)
}

// MuteMember mutes a conference member
func (h *ConferenceHandler) MuteMember(c *fiber.Ctx) error {
	confName := c.Params("name")
	memberID, _ := strconv.Atoi(c.Params("memberId"))

	if err := h.Service.MuteMember(confName, memberID); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "mute", "member": memberID})
}

// UnmuteMember unmutes a conference member
func (h *ConferenceHandler) UnmuteMember(c *fiber.Ctx) error {
	confName := c.Params("name")
	memberID, _ := strconv.Atoi(c.Params("memberId"))

	if err := h.Service.UnmuteMember(confName, memberID); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "unmute", "member": memberID})
}

// DeafMember makes a member deaf
func (h *ConferenceHandler) DeafMember(c *fiber.Ctx) error {
	confName := c.Params("name")
	memberID, _ := strconv.Atoi(c.Params("memberId"))

	if err := h.Service.DeafMember(confName, memberID); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "deaf", "member": memberID})
}

// UndeafMember removes deaf from member
func (h *ConferenceHandler) UndeafMember(c *fiber.Ctx) error {
	confName := c.Params("name")
	memberID, _ := strconv.Atoi(c.Params("memberId"))

	if err := h.Service.UndeafMember(confName, memberID); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "undeaf", "member": memberID})
}

// KickMember kicks a member from conference
func (h *ConferenceHandler) KickMember(c *fiber.Ctx) error {
	confName := c.Params("name")
	memberID, _ := strconv.Atoi(c.Params("memberId"))

	if err := h.Service.KickMember(confName, memberID); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "kick", "member": memberID})
}

// LockConference locks the conference
func (h *ConferenceHandler) LockConference(c *fiber.Ctx) error {
	confName := c.Params("name")

	if err := h.Service.LockConference(confName); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "lock", "conference": confName})
}

// UnlockConference unlocks the conference
func (h *ConferenceHandler) UnlockConference(c *fiber.Ctx) error {
	confName := c.Params("name")

	if err := h.Service.UnlockConference(confName); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "unlock", "conference": confName})
}

// StartRecording starts recording the conference
func (h *ConferenceHandler) StartRecording(c *fiber.Ctx) error {
	confName := c.Params("name")

	var body struct {
		Path string `json:"path"`
	}
	c.BodyParser(&body)

	if body.Path == "" {
		body.Path = "/var/lib/freeswitch/recordings/" + confName + "_" + time.Now().Format("20060102_150405") + ".wav"
	}

	if err := h.Service.StartRecording(confName, body.Path); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "recording_start", "path": body.Path})
}

// StopRecording stops recording
func (h *ConferenceHandler) StopRecording(c *fiber.Ctx) error {
	confName := c.Params("name")

	if err := h.Service.StopRecording(confName); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "recording_stop"})
}

// MuteAll mutes all participants
func (h *ConferenceHandler) MuteAll(c *fiber.Ctx) error {
	confName := c.Params("name")

	if err := h.Service.MuteAll(confName); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "mute_all"})
}

// UnmuteAll unmutes all participants
func (h *ConferenceHandler) UnmuteAll(c *fiber.Ctx) error {
	confName := c.Params("name")

	if err := h.Service.UnmuteAll(confName); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "unmute_all"})
}

// SetFloor gives floor to a member
func (h *ConferenceHandler) SetFloor(c *fiber.Ctx) error {
	confName := c.Params("name")
	memberID, _ := strconv.Atoi(c.Params("memberId"))

	if err := h.Service.SetFloor(confName, memberID); err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(fiber.Map{"status": "ok", "action": "floor", "member": memberID})
}

// ========== Conference Stats ==========

// GetConferenceStats returns conference statistics
func (h *ConferenceHandler) GetConferenceStats(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	// Parse date range
	startStr := c.Query("start")
	endStr := c.Query("end")

	var startDate, endDate time.Time
	var err error

	if startStr != "" {
		startDate, err = time.Parse("2006-01-02", startStr)
		if err != nil {
			startDate = time.Now().AddDate(0, 0, -30) // Default: last 30 days
		}
	} else {
		startDate = time.Now().AddDate(0, 0, -30)
	}

	if endStr != "" {
		endDate, err = time.Parse("2006-01-02", endStr)
		if err != nil {
			endDate = time.Now()
		}
	} else {
		endDate = time.Now()
	}

	stats, err := models.GetConferenceStats(h.DB, tenantID, startDate, endDate)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}

	return c.JSON(stats)
}

// visibleSessions limits a session query to those the caller may see: a
// plain user sees only sessions their own extension was in.
func (h *ConferenceHandler) visibleSessions(c *fiber.Ctx, q *gorm.DB) *gorm.DB {
	if isTenantAdmin(c) {
		return q
	}
	tenantID := middleware.GetTenantID(c)
	ext := (&Handler{DB: h.DB}).callerExtension(c, tenantID)
	if ext == "" {
		return q.Where("1 = 0")
	}
	return q.Where("id IN (?)", h.DB.Model(&models.ConferenceParticipant{}).Select("session_id").
		Where("tenant_id = ? AND caller_id_number = ?", tenantID, ext))
}

// GetConferenceSessions returns conference session history
func (h *ConferenceHandler) GetConferenceSessions(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	confID, _ := strconv.ParseUint(c.Params("id"), 10, 64)

	var sessions []models.ConferenceSession
	query := h.DB.Where("tenant_id = ?", tenantID)

	if confID > 0 {
		query = query.Where("conference_id = ?", confID)
	}

	query = h.visibleSessions(c, query)

	query.Order("start_time DESC").Limit(50).Find(&sessions)
	return c.JSON(sessions)
}

// GetSessionParticipants returns participants for a session
func (h *ConferenceHandler) GetSessionParticipants(c *fiber.Ctx) error {
	sessionID, _ := strconv.ParseUint(c.Params("sessionId"), 10, 64)

	var session models.ConferenceSession
	query := h.DB.Select("id").Where("id = ? AND tenant_id = ?", sessionID, middleware.GetTenantID(c))
	if err := h.visibleSessions(c, query).First(&session).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Session not found"})
	}

	var participants []models.ConferenceParticipant
	h.DB.Where("session_id = ?", sessionID).Order("join_time ASC").Find(&participants)

	return c.JSON(participants)
}
