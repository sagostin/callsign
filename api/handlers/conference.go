package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/modules/conference"
	"errors"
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

// ========== Live Conference Control ==========

var liveConfNameRe = regexp.MustCompile(`^[A-Za-z0-9._\-]+(@[A-Za-z0-9._\-]+)?$`)

// liveRooms finds which of the caller's tenant's rooms a live conference is.
// A tenant's are named "<tenant domain>-<number>". all is true for a system
// admin who has not picked a tenant.
type liveRooms struct {
	all    bool
	prefix string
	rooms  map[string]models.Conference // by number
}

func (h *ConferenceHandler) liveRooms(c *fiber.Ctx) liveRooms {
	tenantID := middleware.GetTenantID(c)
	if tenantID == 0 {
		return liveRooms{all: middleware.GetRole(c) == models.RoleSystemAdmin}
	}
	var t models.Tenant
	if h.DB.Select("domain").First(&t, tenantID).Error != nil || t.Domain == "" {
		return liveRooms{}
	}
	l := liveRooms{prefix: t.Domain + "-", rooms: map[string]models.Conference{}}
	var confs []models.Conference
	// A room deleted while in use still belongs to the tenant. The one in
	// use now, if the number was used again, comes last.
	h.DB.Unscoped().Select("id", "name", "extension").Where("tenant_id = ?", tenantID).
		Order("deleted_at IS NULL, id").Find(&confs)
	for _, conf := range confs {
		l.rooms[conf.Extension] = conf
	}
	return l
}

func (l liveRooms) find(name string) (models.Conference, bool) {
	name, _, _ = strings.Cut(name, "@")
	number, ok := strings.CutPrefix(name, l.prefix)
	if l.prefix == "" || !ok {
		return models.Conference{}, l.all
	}
	conf, ok := l.rooms[number]
	return conf, ok
}

// LiveGuard checks the :name of a live-conference route before it reaches
// an ESL "conference <name> ..." command: the name must be one token (so it
// can't add arguments) and one of the caller's tenant's rooms.
func (h *ConferenceHandler) LiveGuard() fiber.Handler {
	return func(c *fiber.Ctx) error {
		if h.Service == nil {
			return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Conference service not available"})
		}
		name := c.Params("name")
		if name == "" {
			return c.Next()
		}
		if !liveConfNameRe.MatchString(name) {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid conference name"})
		}
		if _, ok := h.liveRooms(c).find(name); !ok {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conference not found"})
		}
		return c.Next()
	}
}

// ListLiveConferences returns active conferences from FreeSWITCH
func (h *ConferenceHandler) ListLiveConferences(c *fiber.Ctx) error {
	live, err := h.Service.ListLive()
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	rooms := h.liveRooms(c)
	mine := live[:0]
	for _, info := range live {
		conf, ok := rooms.find(info.Name)
		if !ok {
			continue
		}
		info.ConferenceID, info.Title, info.Extension = conf.ID, conf.Name, conf.Extension
		if !isTenantAdmin(c) {
			info.Members = nil // how many are in a room, not who
		}
		mine = append(mine, info)
	}
	return c.JSON(mine)
}

// GetLiveConference returns live conference with members
func (h *ConferenceHandler) GetLiveConference(c *fiber.Ctx) error {
	info, err := h.Service.GetLiveConference(c.Params("name"))
	if err != nil {
		return liveError(c, err)
	}
	conf, _ := h.liveRooms(c).find(info.Name)
	info.ConferenceID, info.Title, info.Extension = conf.ID, conf.Name, conf.Extension
	return c.JSON(info)
}

// liveError answers for a command the switch didn't carry out.
func liveError(c *fiber.Ctx, err error) error {
	msg, code := err.Error(), http.StatusInternalServerError
	switch {
	case errors.Is(err, esl.ErrRecordingOff), errors.Is(err, esl.ErrRecordingFull):
		code = http.StatusForbidden
	case errors.Is(err, conference.ErrAlreadyRecording):
		msg, code = "This conference is already being recorded", http.StatusConflict
	case errors.Is(err, conference.ErrNotInUse), strings.HasSuffix(msg, "not found"):
		msg, code = "Nobody is in this conference", http.StatusNotFound
	case strings.HasPrefix(msg, "Non-Existant ID"): // as the switch spells it
		msg, code = "They already left", http.StatusNotFound
	}
	return c.Status(code).JSON(fiber.Map{"error": msg})
}

// onMember handles a live route that acts on one person.
func (h *ConferenceHandler) onMember(action string, do func(*conference.Service, string, int) error) fiber.Handler {
	return func(c *fiber.Ctx) error {
		id, err := strconv.Atoi(c.Params("memberId"))
		if err != nil || id <= 0 {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid member"})
		}
		if err := do(h.Service, c.Params("name"), id); err != nil {
			return liveError(c, err)
		}
		return c.JSON(fiber.Map{"status": "ok", "action": action, "member": id})
	}
}

// onRoom handles a live route that acts on the whole room.
func (h *ConferenceHandler) onRoom(action string, do func(*conference.Service, string) error) fiber.Handler {
	return func(c *fiber.Ctx) error {
		if err := do(h.Service, c.Params("name")); err != nil {
			return liveError(c, err)
		}
		return c.JSON(fiber.Map{"status": "ok", "action": action, "conference": c.Params("name")})
	}
}

// LiveRoutes adds the live-conference routes to a group behind LiveGuard.
func (h *ConferenceHandler) LiveRoutes(add func(method, path string, handler fiber.Handler)) {
	add("GET", "/", h.ListLiveConferences)
	add("GET", "/:name", h.GetLiveConference)
	add("POST", "/:name/mute/:memberId", h.onMember("mute", (*conference.Service).MuteMember))
	add("POST", "/:name/unmute/:memberId", h.onMember("unmute", (*conference.Service).UnmuteMember))
	add("POST", "/:name/deaf/:memberId", h.onMember("deaf", (*conference.Service).DeafMember))
	add("POST", "/:name/undeaf/:memberId", h.onMember("undeaf", (*conference.Service).UndeafMember))
	add("POST", "/:name/kick/:memberId", h.onMember("kick", (*conference.Service).KickMember))
	add("POST", "/:name/floor/:memberId", h.onMember("floor", (*conference.Service).SetFloor))
	add("POST", "/:name/lock", h.onRoom("lock", (*conference.Service).LockConference))
	add("POST", "/:name/unlock", h.onRoom("unlock", (*conference.Service).UnlockConference))
	add("POST", "/:name/record/start", h.onRoom("recording_start", (*conference.Service).StartRecording))
	add("POST", "/:name/record/stop", h.onRoom("recording_stop", (*conference.Service).StopRecording))
	add("POST", "/:name/mute-all", h.onRoom("mute_all", (*conference.Service).MuteAll))
	add("POST", "/:name/unmute-all", h.onRoom("unmute_all", (*conference.Service).UnmuteAll))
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

// conferenceSessionView is a session as the history shows it.
type conferenceSessionView struct {
	models.ConferenceSession
	Title     string `json:"title"`     // the room's name now
	Extension string `json:"extension"` // and its number
	Seconds   int    `json:"seconds"`   // how long it lasted, or has so far
}

// GetConferenceSessions returns the last sessions of a room, or of every
// room for "all".
func (h *ConferenceHandler) GetConferenceSessions(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	// Sessions from before people were stored (no joins) say nothing.
	query := h.DB.Where("tenant_id = ? AND total_joins > 0", tenantID)
	if id := c.Params("id"); id != "all" {
		confID, err := strconv.ParseUint(id, 10, 32)
		if err != nil {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Conference not found"})
		}
		query = query.Where("conference_id = ?", confID)
	}

	var sessions []models.ConferenceSession
	if err := h.visibleSessions(c, query).Order("start_time DESC").Limit(50).Find(&sessions).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch the history"})
	}
	var confs []models.Conference
	h.DB.Unscoped().Select("id", "name", "extension").Where("tenant_id = ?", tenantID).Find(&confs)
	rooms := map[uint]models.Conference{}
	for _, conf := range confs {
		rooms[conf.ID] = conf
	}
	out := make([]conferenceSessionView, len(sessions))
	for i, s := range sessions {
		s.RecordingPath = ""
		conf := rooms[s.ConferenceID]
		out[i] = conferenceSessionView{ConferenceSession: s, Title: conf.Name, Extension: conf.Extension, Seconds: s.Duration()}
	}
	return c.JSON(out)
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
