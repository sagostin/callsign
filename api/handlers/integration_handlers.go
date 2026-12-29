package handlers

import (
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/events"
	"callsign/services/messaging"
	"callsign/utils/egress"

	"github.com/gofiber/fiber/v2"
)

// Integrations: a tenant's connectors (outbound HTTP destinations),
// event subscriptions and their delivery log. Tenant admins only.

const (
	maxConnectors    = 20
	maxSubscriptions = 50
)

// connectorOut is a connector as the tenant sees it: secrets only as
// "set or not".
type connectorOut struct {
	models.Connector
	HasAuthSecret bool `json:"has_auth_secret"`
	Rotating      bool `json:"rotating"` // the previous signing secret still signs
}

func toConnectorOut(c models.Connector) connectorOut {
	return connectorOut{Connector: c, HasAuthSecret: c.AuthSecretEnc != "",
		Rotating: c.PrevSecretUntil != nil && time.Now().Before(*c.PrevSecretUntil)}
}

type connectorIn struct {
	Name           *string `json:"name"`
	URL            *string `json:"url"`
	AuthType       *string `json:"auth_type"`
	AuthUsername   *string `json:"auth_username"`
	AuthHeaderName *string `json:"auth_header_name"`
	AuthSecret     string  `json:"auth_secret"` // empty keeps the saved one
	TimeoutMS      *int    `json:"timeout_ms"`
	Enabled        *bool   `json:"enabled"`
}

func (in *connectorIn) apply(c *models.Connector) string {
	if in.Name != nil {
		c.Name = strings.TrimSpace(*in.Name)
	}
	if c.Name == "" {
		return "Give the connector a name"
	}
	if in.URL != nil {
		c.URL = strings.TrimSpace(*in.URL)
	}
	if !strings.HasPrefix(c.URL, "https://") && !strings.HasPrefix(c.URL, "http://") {
		return "The URL must start with https://"
	}
	if err := egress.CheckURL(c.URL); err != nil {
		return "That address isn't allowed: " + err.Error()
	}
	if in.AuthType != nil {
		switch *in.AuthType {
		case "none", "bearer", "basic", "header":
			if *in.AuthType != c.AuthType {
				c.AuthSecretEnc = "" // a secret for another kind of auth doesn't carry over
			}
			c.AuthType = *in.AuthType
		default:
			return "Choose how the connector signs in"
		}
	}
	if c.AuthType == "" {
		c.AuthType = "none"
	}
	if in.AuthUsername != nil {
		c.AuthUsername = strings.TrimSpace(*in.AuthUsername)
	}
	if in.AuthHeaderName != nil {
		c.AuthHeaderName = strings.TrimSpace(*in.AuthHeaderName)
	}
	if s := strings.TrimSpace(in.AuthSecret); s != "" {
		c.AuthSecretEnc = models.SealSecret(s)
	}
	switch c.AuthType {
	case "none":
		c.AuthSecretEnc, c.AuthUsername, c.AuthHeaderName = "", "", ""
	case "bearer":
		c.AuthUsername, c.AuthHeaderName = "", ""
	case "basic":
		c.AuthHeaderName = ""
		if c.AuthUsername == "" {
			return "Enter the username"
		}
	case "header":
		c.AuthUsername = ""
		if c.AuthHeaderName == "" || strings.ContainsAny(c.AuthHeaderName, " :\r\n") {
			return "Enter the header's name"
		}
	}
	if c.AuthType != "none" && c.AuthSecretEnc == "" {
		return "Enter the secret the receiver expects"
	}
	if in.TimeoutMS != nil {
		c.TimeoutMS = *in.TimeoutMS
	}
	if c.TimeoutMS < 1000 || c.TimeoutMS > 15000 {
		return "The timeout must be between 1 and 15 seconds"
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	return ""
}

func (h *Handler) tenantConnector(c *fiber.Ctx) (*models.Connector, error) {
	id, _ := strconv.Atoi(c.Params("id"))
	var conn models.Connector
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&conn).Error; err != nil {
		return nil, c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Connector not found"})
	}
	return &conn, nil
}

// ListConnectors: GET /api/tenant/integrations/connectors
func (h *Handler) ListConnectors(c *fiber.Ctx) error {
	var rows []models.Connector
	h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("name").Find(&rows)
	out := make([]connectorOut, len(rows))
	for i := range rows {
		out[i] = toConnectorOut(rows[i])
	}
	return c.JSON(fiber.Map{"data": out})
}

// CreateConnector makes a connector and its signing secret, which is in
// this answer only. POST /api/tenant/integrations/connectors
func (h *Handler) CreateConnector(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var n int64
	h.DB.Model(&models.Connector{}).Where("tenant_id = ?", tenantID).Count(&n)
	if n >= maxConnectors {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "A tenant can have at most " + strconv.Itoa(maxConnectors) + " connectors"})
	}
	var in connectorIn
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	conn := models.Connector{TenantID: tenantID, Kind: "http", AuthType: "none", TimeoutMS: 5000, Enabled: true}
	if msg := in.apply(&conn); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	secret := events.NewSigningSecret()
	conn.SigningSecretEnc = models.SealSecret(secret)
	if err := h.DB.Create(&conn).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the connector"})
	}
	if !conn.Enabled {
		h.DB.Model(&conn).Update("enabled", false)
	}
	return c.Status(fiber.StatusCreated).JSON(fiber.Map{"connector": toConnectorOut(conn), "signing_secret": secret})
}

// UpdateConnector: PUT /api/tenant/integrations/connectors/:id
func (h *Handler) UpdateConnector(c *fiber.Ctx) error {
	conn, err := h.tenantConnector(c)
	if conn == nil {
		return err
	}
	var in connectorIn
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if msg := in.apply(conn); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.DB.Select("*").Omit("id", "uuid", "created_at", "tenant_id").Save(conn).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the connector"})
	}
	return c.JSON(fiber.Map{"connector": toConnectorOut(*conn)})
}

// RotateConnectorSecret makes a new signing secret. The old one keeps
// signing alongside it for 24 hours, so receivers can switch over.
// POST /api/tenant/integrations/connectors/:id/rotate-secret
func (h *Handler) RotateConnectorSecret(c *fiber.Ctx) error {
	conn, err := h.tenantConnector(c)
	if conn == nil {
		return err
	}
	secret := events.NewSigningSecret()
	until := time.Now().Add(24 * time.Hour)
	h.DB.Model(conn).Updates(map[string]interface{}{"prev_signing_secret_enc": conn.SigningSecretEnc,
		"signing_secret_enc": models.SealSecret(secret), "prev_secret_until": until})
	conn.PrevSecretUntil = &until
	return c.JSON(fiber.Map{"connector": toConnectorOut(*conn), "signing_secret": secret})
}

// TestConnector posts a test.ping and shows what happened.
// POST /api/tenant/integrations/connectors/:id/test
func (h *Handler) TestConnector(c *fiber.Ctx) error {
	conn, err := h.tenantConnector(c)
	if conn == nil {
		return err
	}
	var in struct {
		Path string `json:"path"`
	}
	json.Unmarshal(c.Body(), &in)
	var t models.Tenant
	h.DB.Select("id", "domain").First(&t, conn.TenantID)
	env := events.Envelope{ID: events.NewEventID(), Type: events.TestPing, Version: 1, OccurredAt: time.Now().UTC(),
		Tenant: events.TenantRef{ID: t.ID, Domain: t.Domain}, Sequence: 1,
		Data: fiber.Map{"message": "A test event from CallSign. Answer with any 2xx status."}}
	body, _ := json.Marshal(env)
	r := events.Post(conn, events.Request{Path: in.Path, Body: body, EventID: env.ID, EventType: env.Type, Attempt: 1}, time.Now())
	return c.JSON(fiber.Map{"ok": r.OK(), "url": r.URL, "status": r.Status, "error": r.Error, "response": r.Response,
		"ms": r.MS, "request_headers": r.Headers, "request_body": string(body)})
}

// DeleteConnector: DELETE /api/tenant/integrations/connectors/:id
func (h *Handler) DeleteConnector(c *fiber.Ctx) error {
	conn, err := h.tenantConnector(c)
	if conn == nil {
		return err
	}
	var n int64
	h.DB.Model(&models.EventSubscription{}).Where("connector_id = ?", conn.ID).Count(&n)
	if n > 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Subscriptions still use this connector: delete or move them first"})
	}
	if codes := models.FeatureCodesUsingConnector(h.DB, conn.TenantID, conn.ID); len(codes) > 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Feature codes still send to this connector (" +
			strings.Join(codes, ", ") + "): change or delete them first"})
	}
	if k, _ := models.CodeCheckOf(h.DB, conn.TenantID); k != nil && k.ConnectorID == conn.ID {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Account codes are checked with this connector: change that on the Account Codes page first"})
	}
	h.DB.Delete(conn)
	return c.SendStatus(fiber.StatusNoContent)
}

// ---- subscriptions ----

type subscriptionIn struct {
	Name        *string  `json:"name"`
	ConnectorID *uint    `json:"connector_id"`
	Path        *string  `json:"path"`
	Events      []string `json:"events"`
	Numbers     []string `json:"numbers"`
	Enabled     *bool    `json:"enabled"`
	// ExternalCallsOnly leaves out calls between extensions.
	ExternalCallsOnly *bool `json:"external_calls_only"`
	// Pull: read with an API key instead of sent to a connector.
	Pull *bool `json:"pull"`
}

func (h *Handler) applySubscription(tenantID uint, in *subscriptionIn, s *models.EventSubscription) string {
	if in.Name != nil {
		s.Name = strings.TrimSpace(*in.Name)
	}
	if in.Pull != nil {
		s.Pull = *in.Pull
	}
	if s.Pull {
		s.ConnectorID, s.Path = 0, ""
	} else if in.ConnectorID != nil {
		var n int64
		h.DB.Model(&models.Connector{}).Where("id = ? AND tenant_id = ?", *in.ConnectorID, tenantID).Count(&n)
		if n == 0 {
			return "Choose one of your connectors"
		}
		s.ConnectorID = *in.ConnectorID
	}
	if s.ConnectorID == 0 && !s.Pull {
		return "Choose a connector"
	}
	if in.Path != nil && !s.Pull {
		s.Path = strings.TrimSpace(*in.Path)
		if strings.Contains(s.Path, "://") || strings.ContainsAny(s.Path, " \r\n") {
			return "The path is added to the connector's URL, like /callsign/events"
		}
	}
	if in.Events != nil {
		known := map[string]bool{"*": true}
		for _, e := range events.Catalogue {
			known[e.Type] = true
			known[e.Type[:strings.Index(e.Type, ".")]+".*"] = true
		}
		var evs []string
		for _, e := range in.Events {
			if e = strings.TrimSpace(e); e == "" {
				continue
			}
			if !known[e] {
				return "Unknown event type: " + e
			}
			evs = append(evs, e)
		}
		s.Events = evs
	}
	if len(s.Events) == 0 {
		return "Choose at least one event"
	}
	if in.ExternalCallsOnly != nil {
		s.ExternalCallsOnly = *in.ExternalCallsOnly
	}
	if in.Numbers != nil {
		var nums []string
		for _, n := range in.Numbers {
			if n = strings.TrimSpace(n); n == "" {
				continue
			}
			e := messaging.E164(h.DB, tenantID, n)
			var count int64
			h.DB.Model(&models.Destination{}).Where("tenant_id = ? AND destination_number IN ?", tenantID, messaging.NumberCandidates(e)).Count(&count)
			if count == 0 {
				return n + " isn't one of your numbers"
			}
			nums = append(nums, e)
		}
		s.Numbers = nums
	}
	if in.Enabled != nil {
		if *in.Enabled && !s.Enabled {
			s.ConsecutiveDead, s.DisabledReason, s.DisabledAt = 0, "", nil // turned back on
		}
		s.Enabled = *in.Enabled
	}
	return ""
}

// ListSubscriptions: GET /api/tenant/integrations/subscriptions
func (h *Handler) ListSubscriptions(c *fiber.Ctx) error {
	var rows []models.EventSubscription
	h.DB.Where("tenant_id = ?", middleware.GetTenantID(c)).Order("id").Find(&rows)
	return c.JSON(fiber.Map{"data": rows, "events": events.Catalogue})
}

// CreateSubscription: POST /api/tenant/integrations/subscriptions
func (h *Handler) CreateSubscription(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var n int64
	h.DB.Model(&models.EventSubscription{}).Where("tenant_id = ?", tenantID).Count(&n)
	if n >= maxSubscriptions {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "A tenant can have at most " + strconv.Itoa(maxSubscriptions) + " subscriptions"})
	}
	var in subscriptionIn
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	s := models.EventSubscription{TenantID: tenantID, Enabled: true}
	if msg := h.applySubscription(tenantID, &in, &s); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.DB.Create(&s).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the subscription"})
	}
	if !s.Enabled {
		h.DB.Model(&s).Update("enabled", false)
	}
	return c.Status(fiber.StatusCreated).JSON(s)
}

func (h *Handler) tenantSubscription(c *fiber.Ctx) (*models.EventSubscription, error) {
	id, _ := strconv.Atoi(c.Params("id"))
	var s models.EventSubscription
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&s).Error; err != nil {
		return nil, c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Subscription not found"})
	}
	return &s, nil
}

// UpdateSubscription: PUT /api/tenant/integrations/subscriptions/:id
func (h *Handler) UpdateSubscription(c *fiber.Ctx) error {
	s, err := h.tenantSubscription(c)
	if s == nil {
		return err
	}
	var in subscriptionIn
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if msg := h.applySubscription(s.TenantID, &in, s); msg != "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.DB.Select("*").Omit("id", "uuid", "created_at", "tenant_id").Save(s).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not save the subscription"})
	}
	return c.JSON(s)
}

// DeleteSubscription: DELETE /api/tenant/integrations/subscriptions/:id.
// Its waiting deliveries are dropped.
func (h *Handler) DeleteSubscription(c *fiber.Ctx) error {
	s, err := h.tenantSubscription(c)
	if s == nil {
		return err
	}
	h.DB.Delete(s)
	h.DB.Where("subscription_id = ?", s.ID).Delete(&models.EventDelivery{})
	return c.SendStatus(fiber.StatusNoContent)
}

// ---- deliveries ----

// ListDeliveries: GET /api/tenant/integrations/deliveries?subscription_id=&status=&before=
func (h *Handler) ListDeliveries(c *fiber.Ctx) error {
	q := h.DB.Where("tenant_id = ?", middleware.GetTenantID(c))
	if id := c.QueryInt("subscription_id"); id > 0 {
		q = q.Where("subscription_id = ?", id)
	}
	if id := c.QueryInt("connector_id"); id > 0 {
		q = q.Where("connector_id = ? AND subscription_id = 0", id)
	}
	if st := c.Query("status"); st != "" {
		if st == "failing" {
			q = q.Where("status = ? AND attempts > 0", models.DeliveryRetry)
		} else {
			q = q.Where("status = ?", st)
		}
	}
	if b := c.QueryInt("before"); b > 0 {
		q = q.Where("id < ?", b)
	}
	var rows []models.EventDelivery
	q.Order("id DESC").Limit(100).Find(&rows)
	return c.JSON(fiber.Map{"data": rows})
}

// GetDelivery shows a delivery with the event it carries.
// GET /api/tenant/integrations/deliveries/:id
func (h *Handler) GetDelivery(c *fiber.Ctx) error {
	id, _ := strconv.Atoi(c.Params("id"))
	var d models.EventDelivery
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&d).Error; err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Delivery not found"})
	}
	var row models.EventOutbox
	h.DB.Select("envelope").First(&row, d.OutboxID)
	return c.JSON(fiber.Map{"delivery": d, "event": json.RawMessage(nonEmptyJSON(row.Envelope))})
}

func nonEmptyJSON(s string) string {
	if s == "" {
		return "null"
	}
	return s
}

// RedeliverDelivery: POST /api/tenant/integrations/deliveries/:id/redeliver
func (h *Handler) RedeliverDelivery(c *fiber.Ctx) error {
	id, _ := strconv.Atoi(c.Params("id"))
	n := events.Redeliver(h.DB, middleware.GetTenantID(c), []uint{uint(id)})
	if n == 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Only delivered or dead deliveries can be sent again, and not checks of an account code"})
	}
	return c.JSON(fiber.Map{"queued": n})
}

// RedeliverDead queues every dead delivery of a subscription again.
// POST /api/tenant/integrations/subscriptions/:id/redeliver-dead
func (h *Handler) RedeliverDead(c *fiber.Ctx) error {
	s, err := h.tenantSubscription(c)
	if s == nil {
		return err
	}
	var ids []uint
	h.DB.Model(&models.EventDelivery{}).Where("subscription_id = ? AND status = ?", s.ID, models.DeliveryDead).Pluck("id", &ids)
	if len(ids) == 0 {
		return c.JSON(fiber.Map{"queued": 0})
	}
	return c.JSON(fiber.Map{"queued": events.Redeliver(h.DB, s.TenantID, ids)})
}
