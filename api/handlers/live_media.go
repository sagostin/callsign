package handlers

import (
	"errors"
	"net/http"
	"time"

	"callsign/middleware"
	"callsign/models"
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
	case errors.Is(err, livemedia.ErrOff):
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
	// What the operator panel offers: Start and Stop only on demand, and
	// nothing when the plan or the tenant has it off.
	mode := models.TranscribeOff
	if tenantID != 0 && models.ModuleEnabled(h.DB, tenantID, models.ModuleTranscription) {
		if s := models.TranscriptionSettingsFor(h.DB, tenantID); s.LiveMaxStreams > 0 {
			mode = s.LiveMode
		}
	}
	return c.JSON(fiber.Map{"data": out, "available": available, "mode": mode})
}
