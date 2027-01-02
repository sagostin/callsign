package handlers

import (
	"errors"
	"net/http"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/livemedia"

	"github.com/gofiber/fiber/v2"
	fiberws "github.com/gofiber/websocket/v2"
)

// liveMediaIdle is how long a stream's socket may go without a frame
// (the module sends audio every 20 ms while the call is up).
const liveMediaIdle = 30 * time.Second

// SetLiveMedia sets the live media stream manager.
func (h *Handler) SetLiveMedia(m *livemedia.Manager) {
	h.LiveMedia = m
}

// LiveMediaSocket is where FreeSWITCH's mod_ws_bridge streams a call's
// audio: /api/live-media/<token>?rate=..&mix=..&uuid=... The one-time token,
// made when the API started the stream, is the only credential, so it is
// checked before the upgrade.
func (h *Handler) LiveMediaSocket(c *fiber.Ctx) error {
	if h.LiveMedia == nil {
		return c.SendStatus(fiber.StatusServiceUnavailable)
	}
	if !fiberws.IsWebSocketUpgrade(c) {
		return c.SendStatus(fiber.StatusUpgradeRequired)
	}
	s, err := h.LiveMedia.Claim(c.Params("token"), c.Query("uuid"), c.Query("rate"), c.Query("mix"))
	if err != nil {
		if errors.Is(err, livemedia.ErrToken) {
			return c.SendStatus(fiber.StatusForbidden)
		}
		return c.SendStatus(fiber.StatusServiceUnavailable)
	}
	c.Locals("live_stream", s)
	return fiberws.New(func(conn *fiberws.Conn) {
		s := conn.Locals("live_stream").(*livemedia.Stream)
		conn.SetReadLimit(1 << 20)
		h.LiveMedia.Serve(s, func() (int, []byte, error) {
			conn.SetReadDeadline(time.Now().Add(liveMediaIdle))
			kind, data, err := conn.ReadMessage()
			if kind == fiberws.TextMessage {
				return livemedia.TextFrame, data, err
			}
			return livemedia.BinaryFrame, data, err
		})
	})(c)
}

// liveMediaStatus maps the manager's refusals to HTTP.
func liveMediaStatus(err error) int {
	switch {
	case errors.Is(err, livemedia.ErrUnavailable):
		return http.StatusServiceUnavailable
	case errors.Is(err, livemedia.ErrOff), errors.Is(err, livemedia.ErrPlan):
		return http.StatusForbidden
	case errors.Is(err, livemedia.ErrTenantLimit), errors.Is(err, livemedia.ErrServerLimit):
		return http.StatusTooManyRequests
	case errors.Is(err, livemedia.ErrStreaming):
		return http.StatusConflict
	case errors.Is(err, livemedia.ErrBadCall):
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

// liveMediaReady checks what starting or stopping a stream needs.
func (h *Handler) liveMediaReady(c *fiber.Ctx) (uint, error) {
	tenantID := middleware.GetTenantID(c)
	switch {
	case tenantID == 0:
		return 0, c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Pick a tenant first"})
	case h.LiveMedia == nil:
		return 0, c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Live transcription isn't running on this server"})
	case !models.ModuleEnabled(h.DB, tenantID, models.ModuleTranscription):
		return 0, c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Transcription is turned off for this tenant", "code": "module_disabled"})
	case h.ESLManager == nil || !h.ESLManager.IsConnected():
		return 0, c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "FreeSWITCH not connected"})
	}
	if err := h.checkChannel(h.liveScopeFor(c), c.Params("uuid")); err != nil {
		return 0, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": err.Error()})
	}
	return tenantID, nil
}

// StartLiveTranscription streams a call's audio to live transcription.
// POST /api/live/calls/:uuid/transcription
func (h *Handler) StartLiveTranscription(c *fiber.Ctx) error {
	tenantID, err := h.liveMediaReady(c)
	if tenantID == 0 {
		return err
	}
	if err := h.LiveMedia.Start(tenantID, c.Params("uuid"), "user"); err != nil {
		return c.Status(liveMediaStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"message": "Starting live transcription"})
}

// StopLiveTranscription ends a call's stream.
// DELETE /api/live/calls/:uuid/transcription
func (h *Handler) StopLiveTranscription(c *fiber.Ctx) error {
	tenantID, err := h.liveMediaReady(c)
	if tenantID == 0 {
		return err
	}
	if err := h.LiveMedia.Stop(c.Params("uuid")); err != nil {
		return c.Status(liveMediaStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.JSON(fiber.Map{"message": "Live transcription stopped"})
}

// ListLiveTranscriptions lists the tenant's calls streaming now.
// GET /api/live/transcriptions
func (h *Handler) ListLiveTranscriptions(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	out := []livemedia.Info{}
	if h.LiveMedia != nil && tenantID != 0 {
		if a := h.LiveMedia.Active(tenantID); a != nil {
			out = a
		}
	}
	available := h.ESLManager != nil && h.ESLManager.LiveMediaAvailable()
	return c.JSON(fiber.Map{"data": out, "available": available, "mode": h.liveMode(tenantID)})
}

// liveMode is when the tenant's calls are transcribed as they happen. Off
// also when the tenant can't have it, except in automatic mode: each call
// then says why it isn't (livemedia.Bridged).
func (h *Handler) liveMode(tenantID uint) string {
	if tenantID == 0 || !models.ModuleEnabled(h.DB, tenantID, models.ModuleTranscription) {
		return models.TranscribeOff
	}
	s := models.TranscriptionSettingsFor(h.DB, tenantID)
	if s.LiveMaxStreams <= 0 && s.LiveMode != models.TranscribeAutomatic {
		return models.TranscribeOff
	}
	return s.LiveMode
}

// myCaptions finds the caller's own call and its stream, on whichever of its
// two legs that is. status is set when it answered with an error.
func (h *Handler) myCaptions(c *fiber.Ctx) (tenantID uint, leg string, stream *livemedia.Info, status int, err error) {
	leg, _, tenantID, status, err = h.liveLeg(c)
	if err != nil {
		return 0, "", nil, status, err
	}
	if h.LiveMedia == nil {
		return 0, "", nil, http.StatusServiceUnavailable, errors.New("Live transcription isn't running on this server")
	}
	peer := esl.GetLegInfo(h.ESLManager, leg).Peer()
	for _, i := range h.LiveMedia.Active(tenantID) {
		if i.CallUUID == leg || i.CallUUID == peer {
			i := i
			return tenantID, leg, &i, 0, nil
		}
	}
	return tenantID, leg, nil, 0, nil
}

// MyCaptions says how live transcription of the caller's own call is going.
// GET /api/live/captions?sip_call_id=
func (h *Handler) MyCaptions(c *fiber.Ctx) error {
	tenantID, _, stream, status, err := h.myCaptions(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	out := fiber.Map{"mode": h.liveMode(tenantID), "state": "", "error": ""}
	if !h.ESLManager.LiveMediaAvailable() {
		out["mode"] = models.TranscribeOff
	}
	if stream != nil {
		out["state"], out["error"] = stream.State, stream.Error
	}
	return c.JSON(out)
}

// StartMyCaptions starts live transcription of the caller's own call.
// POST /api/live/captions/start
func (h *Handler) StartMyCaptions(c *fiber.Ctx) error {
	tenantID, leg, stream, status, err := h.myCaptions(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	if !models.ModuleEnabled(h.DB, tenantID, models.ModuleTranscription) {
		return c.Status(http.StatusForbidden).JSON(fiber.Map{"error": "Transcription is turned off for this tenant", "code": "module_disabled"})
	}
	if stream != nil && stream.State != models.LiveStreamFailed {
		return c.Status(http.StatusAccepted).JSON(fiber.Map{"message": "Live transcription is on"})
	}
	if err := h.LiveMedia.Start(tenantID, leg, "user"); err != nil {
		return c.Status(liveMediaStatus(err)).JSON(fiber.Map{"error": err.Error()})
	}
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"message": "Starting live transcription"})
}

// StopMyCaptions ends it.
// POST /api/live/captions/stop
func (h *Handler) StopMyCaptions(c *fiber.Ctx) error {
	_, _, stream, status, err := h.myCaptions(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	if stream != nil {
		if err := h.LiveMedia.Stop(stream.CallUUID); err != nil {
			return c.Status(liveMediaStatus(err)).JSON(fiber.Map{"error": err.Error()})
		}
	}
	return c.JSON(fiber.Map{"message": "Live transcription stopped"})
}
