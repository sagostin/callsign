package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/callrequest"
	"callsign/services/esl"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// =====================
// Live Call Recording Control
// =====================

// recordingLeg is the leg a start or stop request is about: uuid, or for
// someone's own softphone its call, by the SIP Call-ID the softphone knows.
func (h *Handler) recordingLeg(c *fiber.Ctx) (leg, domain string, tenantID uint, status int, err error) {
	var req struct {
		UUID      string `json:"uuid"`
		SIPCallID string `json:"sip_call_id"`
	}
	if c.BodyParser(&req) != nil || (req.UUID == "" && req.SIPCallID == "") {
		return "", "", 0, http.StatusBadRequest, errors.New("uuid or sip_call_id is required")
	}
	tenantID = middleware.GetTenantID(c)
	if tenantID == 0 {
		return "", "", 0, http.StatusBadRequest, errors.New("Select a tenant first")
	}
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return "", "", 0, http.StatusServiceUnavailable, errors.New("FreeSWITCH not connected")
	}
	domain = h.tenantDomain(tenantID)
	if req.UUID != "" {
		if err := h.checkChannel(h.liveScopeFor(c), req.UUID); err != nil {
			return "", "", 0, http.StatusNotFound, err
		}
		return req.UUID, domain, tenantID, 0, nil
	}
	out, err := h.ESLManager.API("show channels as json")
	if err != nil {
		return "", "", 0, http.StatusBadGateway, errors.New("FreeSWITCH didn't answer")
	}
	for _, leg := range esl.ExtensionLegs(out, h.callerExtension(c, tenantID), domain) {
		if h.channelVar(leg, "sip_call_id") == req.SIPCallID {
			return leg, domain, tenantID, 0, nil
		}
	}
	return "", "", 0, http.StatusNotFound, errors.New("Call not found")
}

// recordingFailed is the answer when a recording couldn't start.
func recordingFailed(err error) (status int, code string) {
	switch {
	case errors.Is(err, esl.ErrRecordingOff):
		return http.StatusForbidden, "module_disabled"
	case errors.Is(err, esl.ErrAlreadyRecorded):
		return http.StatusConflict, "already_recorded"
	case errors.Is(err, esl.ErrNotRecordable):
		return http.StatusConflict, "not_answered"
	}
	return http.StatusBadGateway, "recording_failed"
}

// StartCallRecording records a call that's going on (esl.StartRecording).
func (h *Handler) StartCallRecording(c *fiber.Ctx) error {
	leg, domain, tenantID, status, err := h.recordingLeg(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	rec, started, err := h.startRecording(tenantID, domain, leg)
	if err != nil {
		h.logWarn("LIVE", "StartCallRecording: "+err.Error(), h.reqFields(c, map[string]interface{}{"uuid": leg}))
		status, code := recordingFailed(err)
		msg := err.Error()
		if code == "recording_failed" {
			msg = "Couldn't start recording"
		}
		return c.Status(status).JSON(fiber.Map{"error": msg, "code": code})
	}
	if started {
		h.logInfo("LIVE", "StartCallRecording: started", h.reqFields(c, map[string]interface{}{"uuid": leg, "recording_id": rec.ID}))
	}
	return c.JSON(fiber.Map{"message": "Recording started", "recording_id": rec.ID})
}

// startRecording starts a recording and tells the call, unless leg already
// has one going.
func (h *Handler) startRecording(tenantID uint, domain, leg string) (rec *models.CallRecording, started bool, err error) {
	before := time.Now()
	rec, err = esl.StartRecording(h.DB, h.ESLManager, tenantID, domain, leg)
	if err != nil {
		return nil, false, err
	}
	if started = !rec.StartTime.Before(before); started {
		esl.AnnounceRecording(h.DB, h.ESLManager, tenantID, leg, true)
	}
	return rec, started, nil
}

// StopCallRecording stops a recording someone started during the call.
// Automatic recordings carry on.
func (h *Handler) StopCallRecording(c *fiber.Ctx) error {
	leg, _, tenantID, status, err := h.recordingLeg(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	n, err := esl.StopRecording(h.DB, h.ESLManager, tenantID, leg)
	if err != nil {
		h.logError("LIVE", "StopCallRecording: "+err.Error(), h.reqFields(c, map[string]interface{}{"uuid": leg}))
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "Couldn't stop recording"})
	}
	if n == 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Nothing to stop: no one started a recording here", "code": "not_recording"})
	}
	esl.AnnounceRecording(h.DB, h.ESLManager, tenantID, leg, false)
	return c.JSON(fiber.Map{"message": "Recording stopped"})
}

// GetActiveCallsData returns live channel data from FreeSWITCH
func (h *Handler) GetActiveCallsData(c *fiber.Ctx) error {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.JSON(fiber.Map{"calls": []interface{}{}, "count": 0})
	}

	result, err := h.ESLManager.Client.API("show channels as json")
	if err != nil {
		h.logError("LIVE", "GetActiveCallsData: Failed to get active calls", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to get active calls"})
	}

	return c.JSON(fiber.Map{"raw": filterChannelsJSON(result, h.liveScopeFor(c))})
}

// GetLiveQueueStats returns real-time queue statistics
func (h *Handler) GetLiveQueueStats(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	// Get all queues for tenant
	var queues []models.Queue
	h.DB.Where("tenant_id = ?", tenantID).Find(&queues)

	type QueueStats struct {
		ID              uint   `json:"id"`
		Name            string `json:"name"`
		Extension       string `json:"extension"`
		WaitingCalls    int    `json:"waiting_calls"`
		AvailableAgents int    `json:"available_agents"`
		TotalAgents     int    `json:"total_agents"`
		ActiveCalls     int    `json:"active_calls"`
	}

	stats := make([]QueueStats, len(queues))
	for i, q := range queues {
		qs := QueueStats{
			ID:        q.ID,
			Name:      q.Name,
			Extension: q.Extension,
		}

		// Get live stats from FreeSWITCH if available
		if h.ESLManager != nil && h.ESLManager.IsConnected() {
			// Get agent count
			result, err := h.ESLManager.Client.API(fmt.Sprintf("callcenter_config tier list agents %s", queueFullName(h.DB, q)))
			if err == nil && result != "" {
				lines := countOutputLines(result)
				qs.TotalAgents = lines
			}

			// Get waiting calls
			result, err = h.ESLManager.Client.API(fmt.Sprintf("callcenter_config queue list members %s", queueFullName(h.DB, q)))
			if err == nil && result != "" {
				lines := countOutputLines(result)
				qs.WaitingCalls = lines
			}
		}

		stats[i] = qs
	}

	return c.JSON(stats)
}

// HangupCallByUUID hangs up an active call by its channel UUID
func (h *Handler) HangupCallByUUID(c *fiber.Ctx) error {
	uuid := c.Params("uuid")
	if uuid == "" {
		h.logWarn("LIVE", "HangupCallByUUID: UUID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Call UUID required"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		h.logWarn("LIVE", "HangupCallByUUID: FreeSWITCH not connected", h.reqFields(c, nil))
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH not connected"})
	}
	if err := h.checkChannel(h.liveScopeFor(c), uuid); err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}

	_, err := h.ESLManager.Client.API(fmt.Sprintf("uuid_kill %s", uuid))
	if err != nil {
		h.logError("LIVE", "HangupCallByUUID: Failed to hangup call", h.reqFields(c, map[string]interface{}{"uuid": uuid, "error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to hangup call"})
	}

	h.logInfo("LIVE", "HangupCallByUUID: Call hung up", h.reqFields(c, map[string]interface{}{"uuid": uuid}))
	return c.JSON(fiber.Map{"message": "Hangup command sent", "uuid": uuid})
}

// OriginateCall is the portal's click-to-call: ring from_extension, then
// connect it to to_number through the tenant's dialplan (so outbound
// routes and the extension's call permissions apply). A plain user calls
// from their own extension; from_extension may be left out.
func (h *Handler) OriginateCall(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var req struct {
		FromExtension string `json:"from_extension"`
		ToNumber      string `json:"to_number"`
		AutoAnswer    bool   `json:"auto_answer"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if tenantID == 0 {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Select a tenant first"})
	}
	if middleware.GetRole(c) == models.RoleUser {
		own := h.callerExtension(c, tenantID)
		if own == "" {
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Your account has no extension to call from"})
		}
		if req.FromExtension != "" && req.FromExtension != own {
			return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "You can only place calls from your own extension"})
		}
		req.FromExtension = own
	}
	to := callrequest.Endpoint{Type: "number", Target: strings.TrimSpace(req.ToNumber)}
	var n int64
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", tenantID, to.Target).Count(&n)
	if n > 0 {
		to.Type = "extension"
	}
	r := callrequest.Request{TenantID: tenantID, Source: models.CallSourcePortal, From: callrequest.Endpoint{Type: "extension", Target: req.FromExtension},
		To: &to, AutoAnswer: req.AutoAnswer}
	if cl := middleware.GetClaims(c); cl != nil {
		r.UserID = cl.UserID
	}
	// The portal's limit is the extension's call permissions, not a key's.
	cr, err := callrequest.Place(h.DB, h.callDialer(), r, callrequest.Limits{AllowExternal: true})
	if err != nil {
		status := http.StatusInternalServerError
		if e, ok := err.(*callrequest.Error); ok {
			status = e.Status
		}
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	h.logInfo("LIVE", "OriginateCall: ringing", h.reqFields(c, map[string]interface{}{"from": cr.FromExtension, "to": cr.ToTarget, "call_id": cr.UUID}))
	return c.JSON(fiber.Map{"message": "Ringing " + cr.FromExtension, "from": cr.FromExtension, "to": cr.ToTarget, "call_id": cr.UUID})
}

// GetDeviceRegistrations returns SIP registration status from FreeSWITCH Sofia
func (h *Handler) GetDeviceRegistrations(c *fiber.Ctx) error {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.JSON(fiber.Map{"registrations": []interface{}{}, "connected": false})
	}

	// Query Sofia for all registrations
	result, err := h.ESLManager.Client.API("sofia status profile internal reg")
	if err != nil {
		h.logError("LIVE", "GetDeviceRegistrations: Failed to query registrations", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to query registrations"})
	}

	return c.JSON(fiber.Map{
		"raw":       filterSofiaRegistrations(result, h.liveScopeFor(c)),
		"connected": true,
	})
}

// countOutputLines counts non-empty lines (excluding header) from FreeSWITCH output
func countOutputLines(result string) int {
	count := 0
	for i, c := range result {
		if c == '\n' && i > 0 {
			count++
		}
	}
	if count > 0 {
		count-- // subtract header line
	}
	return count
}

// strToUint converts a string to uint safely
func strToUint(s string) uint {
	v, _ := strconv.ParseUint(s, 10, 64)
	return uint(v)
}

// queueFullName is the queue's name in mod_callcenter: name@domain.
func queueFullName(db *gorm.DB, q models.Queue) string {
	var t models.Tenant
	if db.Select("domain").First(&t, q.TenantID).Error == nil && t.Domain != "" {
		return q.Name + "@" + t.Domain
	}
	return q.Name
}
