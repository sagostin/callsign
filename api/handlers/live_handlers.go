package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/wakeup"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"time"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// =====================
// Live Call Recording Control
// =====================

// StartCallRecording starts recording an active call via ESL
func (h *Handler) StartCallRecording(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		UUID string `json:"uuid"` // Channel UUID to record
	}
	if err := c.BodyParser(&req); err != nil || req.UUID == "" {
		h.logWarn("LIVE", "StartCallRecording: Channel UUID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Channel UUID required"})
	}

	if tenantID != 0 && !models.ModuleEnabled(h.DB, tenantID, models.ModuleRecording) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{
			"error": "Call recording is turned off for this tenant",
			"code":  "module_disabled",
		})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		h.logWarn("LIVE", "StartCallRecording: FreeSWITCH not connected", h.reqFields(c, nil))
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH not connected"})
	}
	if err := h.checkChannel(h.liveScopeFor(c), req.UUID); err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}

	// Same layout as automatic recordings, under /var/lib/freeswitch, which
	// FreeSWITCH writes and the API can read. The time in the name keeps it
	// apart from an automatic recording of the same call.
	now := time.Now()
	domain := fmt.Sprintf("tenant-%d", tenantID)
	var tenant models.Tenant
	if tenantID != 0 && h.DB.Select("id", "domain").First(&tenant, tenantID).Error == nil && tenant.Domain != "" {
		domain = tenant.Domain
	}
	name := fmt.Sprintf("%s_%s", req.UUID, now.Format("150405"))
	recordPath := models.CallRecordingPath(domain, name, now)
	filename := filepath.Base(recordPath)

	// Start recording via FreeSWITCH ESL
	cmd := fmt.Sprintf("uuid_record %s start %s", req.UUID, recordPath)
	_, err := h.ESLManager.Client.API(cmd)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to start recording: " + err.Error()})
	}

	// Save recording record to DB
	recording := &models.CallRecording{
		TenantID:    tenantID,
		CallUUID:    req.UUID,
		FileName:    filename,
		FilePath:    recordPath,
		FileFormat:  "wav",
		StorageType: "local",
		StartTime:   now,
		Notes:       "live-recording-in-progress",
	}
	if tenantID != 0 {
		recording.RetentionDays = models.RecordingRetentionDays(h.DB, tenantID)
		recording.ExpiresAt = now.AddDate(0, 0, recording.RetentionDays)
	}
	h.DB.Create(recording)

	return c.JSON(fiber.Map{
		"message":      "Recording started",
		"recording_id": recording.ID,
		"file_path":    recordPath,
	})
}

// StopCallRecording stops recording an active call via ESL
func (h *Handler) StopCallRecording(c *fiber.Ctx) error {
	var req struct {
		UUID string `json:"uuid"`
	}
	if err := c.BodyParser(&req); err != nil || req.UUID == "" {
		h.logWarn("LIVE", "StopCallRecording: Channel UUID required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Channel UUID required"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		h.logWarn("LIVE", "StopCallRecording: FreeSWITCH not connected", h.reqFields(c, nil))
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH not connected"})
	}
	if err := h.checkChannel(h.liveScopeFor(c), req.UUID); err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}

	// Stop recording via ESL
	cmd := fmt.Sprintf("uuid_record %s stop all", req.UUID)
	_, err := h.ESLManager.Client.API(cmd)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to stop recording: " + err.Error()})
	}

	// Update recording record in DB
	now := time.Now()
	h.DB.Model(&models.CallRecording{}).
		Where("call_uuid = ? AND notes = ? AND tenant_id = ?", req.UUID, "live-recording-in-progress", middleware.GetTenantID(c)).
		Updates(map[string]interface{}{
			"notes":    "completed",
			"end_time": now,
		})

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

// WakeupCallSchedule represents a wake-up call schedule request
type WakeupCallSchedule struct {
	RoomExtension string `json:"room_extension"`
	Time          string `json:"time"` // HH:MM format
	Date          string `json:"date"` // YYYY-MM-DD
	RecordingID   *uint  `json:"recording_id,omitempty"`
}

// ScheduleWakeupESL schedules a wake-up call via FreeSWITCH sched_api
func (h *Handler) ScheduleWakeupESL(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var req WakeupCallSchedule
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("LIVE", "ScheduleWakeupESL: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		h.logWarn("LIVE", "ScheduleWakeupESL: FreeSWITCH not connected", h.reqFields(c, nil))
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH not connected"})
	}

	// Parse the target time
	targetTime, err := time.Parse("2006-01-02 15:04", req.Date+" "+req.Time)
	if err != nil {
		h.logWarn("LIVE", "ScheduleWakeupESL: Invalid date/time format", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid date/time format"})
	}

	// Calculate seconds from now
	delay := int(time.Until(targetTime).Seconds())
	if delay <= 0 {
		h.logWarn("LIVE", "ScheduleWakeupESL: Scheduled time must be in the future", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Scheduled time must be in the future"})
	}

	// Get a recording path for the wakeup message
	audioPath := wakeup.Prompt // Default
	if req.RecordingID != nil {
		var rec models.Recording
		if err := h.DB.Where("id = ? AND tenant_id = ?", *req.RecordingID, tenantID).First(&rec).Error; err == nil {
			audioPath = rec.FilePath
		}
	}

	// Schedule via FreeSWITCH sched_api
	// This creates a scheduled originate that calls the room extension and plays the recording
	groupCall := fmt.Sprintf("originate {ignore_early_media=true}user/%s &playback(%s)", req.RoomExtension, audioPath)
	schedID := fmt.Sprintf("wakeup_%d_%s", tenantID, req.RoomExtension)
	cmd := fmt.Sprintf("sched_api +%d %s %s", delay, schedID, groupCall)

	_, err = h.ESLManager.Client.API(cmd)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to schedule wake-up call: " + err.Error()})
	}

	return c.JSON(fiber.Map{
		"message":    "Wake-up call scheduled",
		"sched_id":   schedID,
		"target":     req.RoomExtension,
		"scheduled":  targetTime,
		"delay_secs": delay,
	})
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

// OriginateCall originates a call from an extension to a destination number
func (h *Handler) OriginateCall(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)

	var req struct {
		FromExtension string `json:"from_extension"`
		ToNumber      string `json:"to_number"`
	}
	if err := c.BodyParser(&req); err != nil {
		h.logWarn("LIVE", "OriginateCall: Invalid request payload", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	if req.FromExtension == "" || req.ToNumber == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "from_extension and to_number are required"})
	}

	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		h.logWarn("LIVE", "OriginateCall: FreeSWITCH not connected", h.reqFields(c, nil))
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH not connected"})
	}

	// Both ends are checked and the call runs through the tenant's own
	// dialplan, so outbound routes and toll restrictions apply. The old code
	// bridged straight to sofia/external and put from_extension into the
	// originate string unchecked, which allowed extra arguments.
	scope := h.liveScopeFor(c)
	if !extensionRe.MatchString(req.FromExtension) || !dialNumberRe.MatchString(req.ToNumber) {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid extension or number"})
	}
	tenantDomain := h.tenantDomain(tenantID)
	if tenantID == 0 || tenantDomain == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Select a tenant first"})
	}
	if scope.extension != "" && scope.extension != req.FromExtension {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "You can only place calls from your own extension"})
	}
	var n int64
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", tenantID, req.FromExtension).Count(&n)
	if n == 0 {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Extension not found"})
	}

	cmd := fmt.Sprintf("originate {origination_caller_id_number=%s}user/%s@%s %s XML %s",
		req.FromExtension, req.FromExtension, tenantDomain, req.ToNumber, tenantDomain)
	jobUUID, err := h.ESLManager.Client.BgAPI(cmd)
	if err != nil {
		h.logError("LIVE", "OriginateCall: Failed to originate call", h.reqFields(c, map[string]interface{}{"error": err.Error()}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to originate call"})
	}

	h.logInfo("LIVE", "OriginateCall: Call originated", h.reqFields(c, map[string]interface{}{"from": req.FromExtension, "to": req.ToNumber, "job_uuid": jobUUID}))
	return c.JSON(fiber.Map{
		"message":  "Originate command sent",
		"from":     req.FromExtension,
		"to":       req.ToNumber,
		"job_uuid": jobUUID,
	})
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
