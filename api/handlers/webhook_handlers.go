package handlers

import (
	"bytes"
	"callsign/models"
	"callsign/services/messaging"
	"callsign/services/passon"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
)

// WebhookHandler handles inbound carrier webhooks
type WebhookHandler struct {
	MsgManager *messaging.Manager
	Pass       *passon.Sender // nil unless several servers share the load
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

// connectorRequest checks a webhook for a connector: the connector
// exists and is set up, and the request carries its valid signature.
// With no webhook key the connector refuses every webhook, unless
// MESSAGING_INSECURE_WEBHOOKS=true (development). conn nil means the
// answer has been sent.
func (h *WebhookHandler) connectorRequest(c *fiber.Ctx, conn *models.MessagingProvider, provider messaging.SMSProvider) (*http.Request, error) {
	if conn == nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "connector_not_found"})
	}
	if provider == nil {
		return nil, c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "connector_not_configured"})
	}
	httpReq, err := fiberToHTTPRequest(c)
	if err != nil {
		return nil, c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to convert request"})
	}
	if h.MsgManager.Config.MessagingInsecureWebhooks {
		return httpReq, nil
	}
	key := h.MsgManager.WebhookKey(conn)
	if key == "" {
		log.WithField("connector_id", conn.ID).Error("Messaging webhook refused: the connector has no webhook key")
		return nil, c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "connector_not_configured"})
	}
	if err := provider.VerifyWebhook(httpReq, key); err != nil {
		log.WithError(err).WithField("connector_id", conn.ID).Warn("Messaging webhook verification failed")
		return nil, c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid webhook signature"})
	}
	return httpReq, nil
}

func (h *WebhookHandler) byUUID(c *fiber.Ctx) (*models.MessagingProvider, messaging.SMSProvider) {
	conn, provider, err := h.MsgManager.ConnectorByUUID(c.Params("uuid"))
	if err != nil {
		return nil, nil
	}
	return conn, provider
}

// ConnectorInbound: POST /api/webhooks/messaging/:uuid/inbound
func (h *WebhookHandler) ConnectorInbound(c *fiber.Ctx) error {
	if h.MsgManager == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Messaging not configured"})
	}
	conn, provider := h.byUUID(c)
	return h.inbound(c, conn, provider)
}

// ConnectorStatus: POST /api/webhooks/messaging/:uuid/status
func (h *WebhookHandler) ConnectorStatus(c *fiber.Ctx) error {
	if h.MsgManager == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Messaging not configured"})
	}
	conn, provider := h.byUUID(c)
	return h.status(c, conn, provider)
}

// TelnyxInbound is the old inbound URL, kept for the system Telnyx
// connector until carriers point at the connector's own URL.
func (h *WebhookHandler) TelnyxInbound(c *fiber.Ctx) error {
	if h.MsgManager == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Messaging not configured"})
	}
	conn, provider := h.MsgManager.LegacyTelnyxConnector()
	return h.inbound(c, conn, provider)
}

// TelnyxStatus is the old status URL (see TelnyxInbound).
func (h *WebhookHandler) TelnyxStatus(c *fiber.Ctx) error {
	if h.MsgManager == nil {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "Messaging not configured"})
	}
	conn, provider := h.MsgManager.LegacyTelnyxConnector()
	return h.status(c, conn, provider)
}

// logWebhook records a webhook in its connector's log once answered.
func (h *WebhookHandler) logWebhook(c *fiber.Ctx, conn *models.MessagingProvider, e *models.MessagingConnectorLog, started time.Time) {
	if conn == nil {
		return
	}
	e.ConnectorID = conn.ID
	e.HTTPStatus = c.Response().StatusCode()
	e.OK = e.HTTPStatus >= 200 && e.HTTPStatus < 300
	messaging.LogConnectorRequest(h.MsgManager.DB, *e, started)
}

// parseFailed answers a webhook that isn't in the connector's format:
// the reason, when the adapter gives one, helps whoever wrote the sender.
func parseFailed(c *fiber.Ctx, e *models.MessagingConnectorLog, err error) error {
	msg := "Failed to parse webhook"
	var bad *messaging.ErrBadPayload
	if errors.As(err, &bad) {
		msg = bad.Msg
	}
	e.Detail = msg
	return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
}

func (h *WebhookHandler) inbound(c *fiber.Ctx, conn *models.MessagingProvider, provider messaging.SMSProvider) error {
	started := time.Now()
	entry := &models.MessagingConnectorLog{Kind: messaging.LogInbound}
	defer h.logWebhook(c, conn, entry, started)
	httpReq, err := h.connectorRequest(c, conn, provider)
	if httpReq == nil {
		entry.Detail = "refused: " + string(c.Response().Body())
		return err
	}
	inbound, err := provider.ParseInboundWebhook(httpReq)
	if err != nil {
		log.WithError(err).Error("Failed to parse inbound messaging webhook")
		return parseFailed(c, entry, err)
	}
	entry.From, entry.To, entry.ExternalID = inbound.From, inbound.To, inbound.MessageID
	fields := log.Fields{"connector_id": conn.ID, "from": inbound.From, "to": inbound.To, "message_id": inbound.MessageID}
	// The tenant's own server tells its people. Without it, the text is at
	// least kept.
	if h.Pass != nil {
		if home := models.Elsewhere(h.MsgManager.DB, h.MsgManager.InboundTenant(conn, inbound)); home != "" && h.Pass.Reachable(home) {
			if sent, err := h.Pass.To(c, home); sent && c.Response().StatusCode() != http.StatusServiceUnavailable {
				entry.Detail = "passed on to " + home
				return err
			}
			c.Response().Reset()
		}
	}
	dup, err := h.MsgManager.HandleInbound(conn, inbound)
	switch {
	case errors.Is(err, messaging.ErrNoDestination):
		// Not a number of ours: say so once rather than have it retried.
		log.WithFields(fields).Warn("Inbound SMS for an unknown number ignored")
		entry.Detail = "ignored: no texting number matches the to number"
		return ack(c, provider, "ignored")
	case errors.Is(err, messaging.ErrWrongTenant):
		log.WithFields(fields).Warn("Inbound SMS refused: the number belongs to another tenant")
		entry.Detail = "refused: the number belongs to another tenant"
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "number_not_found"})
	case err != nil:
		log.WithError(err).WithFields(fields).Error("Failed to route inbound SMS")
		entry.Detail = "failed: " + err.Error()
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to process inbound message"})
	case dup:
		entry.Detail = "duplicate: already stored"
		return ack(c, provider, "duplicate")
	}
	log.WithFields(fields).Info("Inbound SMS processed")
	entry.Detail = "received"
	return ack(c, provider, "ok")
}

// ack answers an inbound webhook CallSign took: in the carrier's own
// form if its adapter has one, else {"status": ...}.
func ack(c *fiber.Ctx, provider messaging.SMSProvider, status string) error {
	if a, ok := provider.(messaging.InboundAcker); ok {
		ct, body := a.InboundAck()
		c.Set(fiber.HeaderContentType, ct)
		return c.Send(body)
	}
	return c.JSON(fiber.Map{"status": status})
}

func (h *WebhookHandler) status(c *fiber.Ctx, conn *models.MessagingProvider, provider messaging.SMSProvider) error {
	started := time.Now()
	entry := &models.MessagingConnectorLog{Kind: messaging.LogStatus}
	defer h.logWebhook(c, conn, entry, started)
	httpReq, err := h.connectorRequest(c, conn, provider)
	if httpReq == nil {
		entry.Detail = "refused: " + string(c.Response().Body())
		return err
	}
	status, err := provider.ParseStatusWebhook(httpReq)
	if err != nil {
		log.WithError(err).Error("Failed to parse messaging status webhook")
		return parseFailed(c, entry, err)
	}
	entry.ExternalID, entry.Detail = status.MessageID, status.Status
	if status.ErrorCode != "" || status.ErrorMsg != "" {
		entry.Detail += ": " + strings.TrimSpace(status.ErrorCode+" "+status.ErrorMsg)
	}
	if err := h.MsgManager.HandleStatusUpdate(conn.ID, status); err != nil {
		log.WithError(err).Error("Failed to handle status update")
		entry.Detail = "failed: " + err.Error()
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to process status"})
	}
	return c.JSON(fiber.Map{"status": "ok"})
}
