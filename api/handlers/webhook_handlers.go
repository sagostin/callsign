package handlers

import (
	"bytes"
	"callsign/services/messaging"
	"errors"
	"net/http"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
)

// WebhookHandler handles inbound carrier webhooks
type WebhookHandler struct {
	MsgManager *messaging.Manager
}

// NewWebhookHandler creates a new webhook handler
func NewWebhookHandler(mgr *messaging.Manager) *WebhookHandler {
	return &WebhookHandler{MsgManager: mgr}
}

// fiberToHTTPRequest converts a Fiber context into a standard *http.Request.
// This is needed because provider webhook methods expect *http.Request
// but Fiber uses fasthttp under the hood.
func fiberToHTTPRequest(c *fiber.Ctx) (*http.Request, error) {
	req, err := http.NewRequest(c.Method(), c.OriginalURL(), bytes.NewReader(c.Body()))
	if err != nil {
		return nil, err
	}
	// Copy headers
	c.Request().Header.VisitAll(func(key, value []byte) {
		req.Header.Set(string(key), string(value))
	})
	return req, nil
}

// telnyxRequest finds the Telnyx provider and checks the webhook's
// signature. Unsigned or badly signed webhooks are refused; only
// MESSAGING_INSECURE_WEBHOOKS=true (development) skips the check, and
// with no public key set every webhook is refused.
func (h *WebhookHandler) telnyxRequest(c *fiber.Ctx) (messaging.SMSProvider, *http.Request, error) {
	if h.MsgManager == nil {
		return nil, nil, c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Messaging not configured"})
	}
	provider := h.MsgManager.ProviderByName("telnyx")
	if provider == nil {
		return nil, nil, c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Telnyx provider not configured"})
	}
	httpReq, err := fiberToHTTPRequest(c)
	if err != nil {
		return nil, nil, c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to convert request"})
	}
	cfg := h.MsgManager.Config
	if cfg.MessagingInsecureWebhooks {
		return provider, httpReq, nil
	}
	if cfg.TelnyxWebhookSecret == "" {
		log.Error("Telnyx webhook refused: set TELNYX_PUBLIC_KEY (the account's public key) to accept them")
		return nil, nil, c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Webhook verification isn't set up"})
	}
	if err := provider.VerifyWebhook(httpReq, cfg.TelnyxWebhookSecret); err != nil {
		log.WithError(err).Warn("Telnyx webhook verification failed")
		return nil, nil, c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid webhook signature"})
	}
	return provider, httpReq, nil
}

// TelnyxInbound handles inbound SMS/MMS webhooks from Telnyx
func (h *WebhookHandler) TelnyxInbound(c *fiber.Ctx) error {
	provider, httpReq, err := h.telnyxRequest(c)
	if provider == nil {
		return err
	}
	inbound, err := provider.ParseInboundWebhook(httpReq)
	if err != nil {
		log.WithError(err).Error("Failed to parse Telnyx inbound webhook")
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Failed to parse webhook"})
	}
	dup, err := h.MsgManager.HandleInbound("telnyx", inbound)
	switch {
	case errors.Is(err, messaging.ErrNoDestination):
		// Not a number of ours: say so once rather than have it retried.
		log.WithFields(log.Fields{"to": inbound.To, "message_id": inbound.MessageID}).Warn("Inbound SMS for an unknown number ignored")
		return c.JSON(fiber.Map{"status": "ignored"})
	case err != nil:
		log.WithError(err).Error("Failed to route inbound SMS")
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to process inbound message"})
	case dup:
		return c.JSON(fiber.Map{"status": "duplicate"})
	}
	log.WithFields(log.Fields{"from": inbound.From, "to": inbound.To, "message_id": inbound.MessageID}).Info("Inbound SMS processed")
	return c.JSON(fiber.Map{"status": "ok"})
}

// TelnyxStatus handles delivery status webhooks from Telnyx
func (h *WebhookHandler) TelnyxStatus(c *fiber.Ctx) error {
	provider, httpReq, err := h.telnyxRequest(c)
	if provider == nil {
		return err
	}
	status, err := provider.ParseStatusWebhook(httpReq)
	if err != nil {
		log.WithError(err).Error("Failed to parse Telnyx status webhook")
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Failed to parse webhook"})
	}
	if err := h.MsgManager.HandleStatusUpdate(status); err != nil {
		log.WithError(err).Error("Failed to handle status update")
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to process status"})
	}
	return c.JSON(fiber.Map{"status": "ok"})
}
