package handlers

import (
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/queuecallback"

	"github.com/gofiber/fiber/v2"
)

type wallboardAgent struct {
	ID        uint   `json:"id"` // the queue's agent row, for pause and unpause
	Extension string `json:"extension"`
	Name      string `json:"name"`
	State     string `json:"state"`    // queuecallback.Agent…
	For       int64  `json:"for"`      // seconds in it, -1 when not known
	ReadyIn   int64  `json:"ready_in"` // seconds until offered callers again
	Paused    bool   `json:"paused"`   // on break, though maybe still on a call
	SignedIn  bool   `json:"signed_in"`
}

type wallboardQueue struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	Extension   string `json:"extension"`
	AvgWaitTime int    `json:"avg_wait_time"` // seconds, of the last hour's calls
	// Today is how many calls that ended today were answered within
	// AnswerWithin seconds. Under AlertShare percent, admins are told.
	Today        models.QueueShare             `json:"today"`
	AnswerWithin int                           `json:"answer_within"`
	AlertShare   int                           `json:"alert_share"`
	AlertWait    int                           `json:"alert_wait"`
	Waiting      []queuecallback.WaitingCaller `json:"waiting"`
	Agents       []wallboardAgent              `json:"agents"`
}

type wallboardCallback struct {
	models.QueueCallback
	QueueName string `json:"queue_name"`
}

// How far back, and how many, ended callbacks the wallboard shows.
const (
	wallboardEndedFor = 24 * time.Hour
	wallboardEndedMax = 20
)

// GetQueueWallboard is the tenant's queues now: who waits, what each agent
// is doing, and the callbacks promised. "live" is false when FreeSWITCH
// couldn't say; waiting callers and agents' states are then left out, so
// nobody takes an unknown queue for an empty one.
func (h *Handler) GetQueueWallboard(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	fail := func(err error) error {
		h.logError("API", "GetQueueWallboard: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the wallboard"})
	}
	var tenant models.Tenant
	if err := h.DB.Select("id", "domain").First(&tenant, tenantID).Error; err != nil {
		return fail(err)
	}
	var queues []models.Queue
	if err := h.DB.Where("tenant_id = ? AND enabled = ?", tenantID, true).Order("name, id").Find(&queues).Error; err != nil {
		return fail(err)
	}
	var rows []models.QueueAgent
	if err := h.DB.Where("tenant_id = ?", tenantID).Order("tier_level, tier_position, id").Find(&rows).Error; err != nil {
		return fail(err)
	}
	var exts []models.Extension
	if err := h.DB.Select("extension", "effective_caller_id_name").Where("tenant_id = ?", tenantID).Find(&exts).Error; err != nil {
		return fail(err)
	}
	names := map[string]string{}
	for _, e := range exts {
		names[e.Extension] = e.EffectiveCallerIDName
	}

	now := time.Now()
	live := h.ESLManager != nil && h.ESLManager.IsConnected()
	var inUse map[string]bool
	if live {
		var err error
		inUse, err = queuecallback.PhonesInUse(h.ESLManager)
		live = err == nil
	}
	shares, err := models.QueueShares(h.DB, tenantID, models.DayStart(h.DB, tenantID, now))
	if err != nil {
		return fail(err)
	}
	skills, err := models.QueueSkills(h.DB, tenantID)
	if err != nil {
		return fail(err)
	}
	board := make([]wallboardQueue, len(queues))
	states := make([]map[string]queuecallback.LiveAgent, len(queues))
	for i, q := range queues {
		board[i] = wallboardQueue{ID: q.ID, Name: q.Name, Extension: q.Extension,
			Today: shares[q.ID], AnswerWithin: q.AnswerWithin, AlertShare: q.AlertShare, AlertWait: q.AlertWait,
			Waiting: []queuecallback.WaitingCaller{}, Agents: []wallboardAgent{},
			AvgWaitTime: int(models.EstimatedQueueWait(h.DB, tenantID, q.Name, tenant.Domain, now).Seconds())}
		if !live || !models.ValidQueueName(q.Name) {
			continue
		}
		q.Agents = nil
		for _, r := range rows {
			if r.QueueID == q.ID {
				q.Agents = append(q.Agents, r)
			}
		}
		callers, agents, err := queuecallback.Look(h.ESLManager, q.SwitchQueues(skills, tenant.Domain), tenant.Domain, inUse, models.SwitchNow())
		if err != nil {
			h.logWarn("API", "GetQueueWallboard: "+err.Error(), h.reqFields(c, nil))
			live = false
			continue
		}
		board[i].Waiting = callers
		states[i] = map[string]queuecallback.LiveAgent{}
		for _, a := range agents {
			states[i][a.Name] = a
		}
	}
	for i, q := range queues {
		if !live {
			board[i].Waiting = []queuecallback.WaitingCaller{}
		}
		for _, r := range rows {
			if r.QueueID != q.ID {
				continue
			}
			ext, _, _ := strings.Cut(r.AgentName, "@")
			a := wallboardAgent{ID: r.ID, Extension: ext, Name: names[ext], State: queuecallback.AgentUnknown, For: -1,
				Paused: r.LiveStatus() == models.AgentStatusOnBreak, SignedIn: r.LiveStatus() != models.AgentStatusLoggedOut}
			if s, ok := states[i][r.AgentName]; ok && live {
				a.State, a.For, a.ReadyIn = s.State, s.For, s.ReadyIn
				// FreeSWITCH puts agents who miss too many calls on break itself.
				a.Paused = a.Paused || s.State == queuecallback.AgentOnBreak
			}
			board[i].Agents = append(board[i].Agents, a)
		}
	}

	callbacks, err := h.wallboardCallbacks(tenantID, now)
	if err != nil {
		return fail(err)
	}
	return c.JSON(fiber.Map{"live": live, "queues": board, "callbacks": callbacks})
}

// wallboardCallbacks are the open callbacks, in the order they are served,
// then those that ended lately, newest first.
func (h *Handler) wallboardCallbacks(tenantID uint, now time.Time) ([]wallboardCallback, error) {
	var open, ended []models.QueueCallback
	if err := h.DB.Where("tenant_id = ? AND completed_at IS NULL", tenantID).Order("requested_at, id").Find(&open).Error; err != nil {
		return nil, err
	}
	if err := h.DB.Where("tenant_id = ? AND completed_at > ?", tenantID, now.Add(-wallboardEndedFor)).
		Order("completed_at DESC, id DESC").Limit(wallboardEndedMax).Find(&ended).Error; err != nil {
		return nil, err
	}
	queuecallback.InOrder(open)
	var queues []models.Queue
	if err := h.DB.Unscoped().Select("id", "name").Where("tenant_id = ?", tenantID).Find(&queues).Error; err != nil {
		return nil, err
	}
	names := map[uint]string{}
	for _, q := range queues {
		names[q.ID] = q.Name
	}
	out := []wallboardCallback{}
	for _, cb := range append(open, ended...) {
		out = append(out, wallboardCallback{cb, names[cb.QueueID]})
	}
	return out, nil
}

// CancelQueueCallback takes a callback that hasn't started off the list.
func (h *Handler) CancelQueueCallback(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}
	queueID, _ := strconv.ParseUint(c.Params("id"), 10, 32)
	id, _ := strconv.ParseUint(c.Params("callbackId"), 10, 32)
	by := claims.Username
	if by == "" {
		by = "an administrator"
	}
	switch err := queuecallback.Cancel(h.DB, middleware.GetTenantID(c), uint(queueID), uint(id), by, time.Now()); {
	case errors.Is(err, queuecallback.ErrNotFound):
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Callback not found"})
	case errors.Is(err, queuecallback.ErrStarted):
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This callback is already being made, or has ended"})
	case err != nil:
		h.logError("API", "CancelQueueCallback: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't cancel the callback"})
	}
	return c.JSON(fiber.Map{"message": "Callback cancelled"})
}
