package handlers

import (
	"fmt"
	"net/mail"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/fax/delivery"
	"callsign/utils/egress"

	"github.com/gofiber/fiber/v2"
)

// faxEndpointInput is what the delivery editor sends.
type faxEndpointInput struct {
	BoxID        *uint  `json:"box_id"`
	Name         string `json:"name"`
	EndpointType string `json:"endpoint_type"`
	Endpoint     string `json:"endpoint"`
	Priority     *uint  `json:"priority"`
	Events       string `json:"events"`
	EmailKind    string `json:"email_kind"`
	Inline       bool   `json:"inline"`
	Enabled      *bool  `json:"enabled"`
}

// faxEndpointView is an endpoint as the UI shows it: the signing secret
// only as a hint.
type faxEndpointView struct {
	models.FaxEndpoint
	SecretHint string `json:"secret_hint,omitempty"`
}

func faxEndpointViewOf(ep models.FaxEndpoint) faxEndpointView {
	v := faxEndpointView{FaxEndpoint: ep}
	if ep.Secret != "" {
		v.SecretHint = "whsec_…" + ep.Secret[max(0, len(ep.Secret)-4):]
	}
	return v
}

// apply checks an input and copies it onto an endpoint.
func (in faxEndpointInput) apply(fh *FaxHandler, tenantID uint, ep *models.FaxEndpoint) error {
	db := fh.Handler.DB
	ep.Name = strings.TrimSpace(in.Name)
	if len(ep.Name) > 100 {
		return fmt.Errorf("the name is too long")
	}
	ep.EndpointType = in.EndpointType
	ep.Endpoint = strings.TrimSpace(in.Endpoint)
	ep.Events = in.Events
	if ep.Events == "" {
		ep.Events = models.FaxEventReceived
	}
	if ep.Events != models.FaxEventReceived && ep.Events != models.FaxEventSent && ep.Events != "all" {
		return fmt.Errorf("events must be received, sent or all")
	}
	if in.Priority != nil {
		if *in.Priority > 999 {
			return fmt.Errorf("priority runs from 0 to 999")
		}
		ep.Priority = *in.Priority
	}
	if in.Enabled != nil {
		ep.Enabled = *in.Enabled
	}
	ep.EmailKind, ep.Inline = "", false
	switch ep.EndpointType {
	case models.FaxEndpointEmail:
		addrs := delivery.SplitAddresses(ep.Endpoint)
		if len(addrs) == 0 {
			return fmt.Errorf("enter at least one email address")
		}
		if len(addrs) > 20 {
			return fmt.Errorf("at most 20 addresses")
		}
		for _, a := range addrs {
			if p, err := mail.ParseAddress(a); err != nil || p.Address != a {
				return fmt.Errorf("%q is not an email address", a)
			}
		}
		ep.Endpoint = strings.Join(addrs, ", ")
		ep.EmailKind = in.EmailKind
		switch ep.EmailKind {
		case "":
			ep.EmailKind = models.FaxEmailFull
		case models.FaxEmailFull, models.FaxEmailReport:
		case models.FaxEmailFullFailure:
			if ep.Events == models.FaxEventReceived {
				return fmt.Errorf("\"only when sending fails\" applies to sent faxes")
			}
		default:
			return fmt.Errorf("unknown email kind")
		}
	case models.FaxEndpointWebhook:
		if !strings.HasPrefix(ep.Endpoint, "https://") && !strings.HasPrefix(ep.Endpoint, "http://") {
			return fmt.Errorf("the webhook URL must start with https://")
		}
		if len(ep.Endpoint) > 2000 {
			return fmt.Errorf("the URL is too long")
		}
		if err := egress.CheckURL(ep.Endpoint); err != nil {
			return fmt.Errorf("that address can't be used: %v", err)
		}
		ep.Inline = in.Inline
		if ep.Secret == "" {
			ep.Secret = delivery.NewSecret()
		}
	case models.FaxEndpointExtension:
		var n int64
		db.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", tenantID, ep.Endpoint).Count(&n)
		if n == 0 {
			return fmt.Errorf("extension %q not found", ep.Endpoint)
		}
		if ep.Events != models.FaxEventReceived {
			return fmt.Errorf("an extension only gets received faxes")
		}
	default:
		return fmt.Errorf("endpoint type must be email, webhook or extension")
	}
	if ep.EndpointType != models.FaxEndpointWebhook {
		ep.Secret = ""
	}
	return nil
}

// faxBoxOf returns one of the tenant's boxes.
func (fh *FaxHandler) faxBoxOf(tenantID uint, id uint) (*models.FaxBox, error) {
	var box models.FaxBox
	if err := fh.Handler.DB.Where("id = ? AND tenant_id = ?", id, tenantID).First(&box).Error; err != nil {
		return nil, err
	}
	return &box, nil
}

// endpointsFor lists a box's endpoints, or the tenant's (box 0).
func (fh *FaxHandler) endpointsFor(tenantID, boxID uint) []faxEndpointView {
	var eps []models.FaxEndpoint
	q := fh.Handler.DB.Where("tenant_id = ?", tenantID)
	if boxID > 0 {
		q = q.Where("type = ? AND fax_box_id = ?", "box", boxID)
	} else {
		q = q.Where("type = ?", "tenant")
	}
	q.Order("priority, id").Find(&eps)
	out := make([]faxEndpointView, 0, len(eps))
	for _, ep := range eps {
		out = append(out, faxEndpointViewOf(ep))
	}
	return out
}

// ListFaxEndpoints returns where faxes go: GET /fax/endpoints?box_id=N
// gives a box's endpoints (with the tenant's, which they replace), and
// without box_id the tenant's.
func (fh *FaxHandler) ListFaxEndpoints(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	out := fiber.Map{
		"links":   fh.Handler.Config != nil && fh.Handler.Config.PublicURL != "",
		"tenant":  fh.endpointsFor(tenantID, 0),
		"retries": fiber.Map{"webhook": delivery.MaxTries(models.FaxEndpointWebhook), "extension": delivery.MaxTries(models.FaxEndpointExtension)},
	}
	if id, _ := strconv.ParseUint(c.Query("box_id"), 10, 64); id > 0 {
		box, err := fh.faxBoxOf(tenantID, uint(id))
		if err != nil {
			return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
		}
		out["box"] = fh.endpointsFor(tenantID, box.ID)
		out["notify_sender"] = firstNonEmptyStr(box.NotifySender, "failure")
		out["inbound_mode"] = firstNonEmptyStr(box.InboundMode, models.FaxInboundReceive)
		out["extension"] = box.Extension
		out["notify_emails"] = box.NotifyEmails
		out["email_on_receive"] = box.EmailOnReceive
	}
	return c.JSON(out)
}

// CreateFaxEndpoint adds an endpoint to a box (box_id) or the tenant. A
// webhook's signing secret is returned this once.
func (fh *FaxHandler) CreateFaxEndpoint(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var in faxEndpointInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	ep := models.FaxEndpoint{TenantID: &tenantID, Type: "tenant", TypeID: tenantID, Enabled: true}
	if in.BoxID != nil && *in.BoxID > 0 {
		box, err := fh.faxBoxOf(tenantID, *in.BoxID)
		if err != nil {
			return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Fax box not found"})
		}
		ep.Type, ep.TypeID, ep.FaxBoxID = "box", box.ID, &box.ID
	}
	if err := in.apply(fh, tenantID, &ep); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": capitalizeFirst(err.Error())})
	}
	if err := fh.Handler.DB.Create(&ep).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the endpoint"})
	}
	out := fiber.Map{"endpoint": faxEndpointViewOf(ep)}
	if ep.Secret != "" {
		out["secret"] = ep.Secret
	}
	return c.Status(fiber.StatusCreated).JSON(out)
}

// findEndpoint returns one of the tenant's endpoints.
func (fh *FaxHandler) findEndpoint(c *fiber.Ctx) (*models.FaxEndpoint, error) {
	var ep models.FaxEndpoint
	err := fh.Handler.DB.Where("id = ? AND tenant_id = ? AND type IN ?", c.Params("epId"), middleware.GetTenantID(c), []string{"box", "tenant"}).First(&ep).Error
	return &ep, err
}

// UpdateFaxEndpoint changes an endpoint; its scope stays as it was.
func (fh *FaxHandler) UpdateFaxEndpoint(c *fiber.Ctx) error {
	ep, err := fh.findEndpoint(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Endpoint not found"})
	}
	var in faxEndpointInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	if err := in.apply(fh, middleware.GetTenantID(c), ep); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": capitalizeFirst(err.Error())})
	}
	if err := fh.Handler.DB.Select("*").Omit("id", "created_at", "deleted_at", "type", "type_id", "fax_box_id", "tenant_id").Save(ep).Error; err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the endpoint"})
	}
	out := fiber.Map{"endpoint": faxEndpointViewOf(*ep)}
	return c.JSON(out)
}

// DeleteFaxEndpoint removes an endpoint.
func (fh *FaxHandler) DeleteFaxEndpoint(c *fiber.Ctx) error {
	ep, err := fh.findEndpoint(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Endpoint not found"})
	}
	fh.Handler.DB.Delete(ep)
	return c.JSON(fiber.Map{"message": "Endpoint deleted"})
}

// RotateFaxEndpointSecret gives a webhook a new signing secret, returned
// this once. The old one stops working at once.
func (fh *FaxHandler) RotateFaxEndpointSecret(c *fiber.Ctx) error {
	ep, err := fh.findEndpoint(c)
	if err != nil || ep.EndpointType != models.FaxEndpointWebhook {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Webhook not found"})
	}
	ep.Secret = delivery.NewSecret()
	fh.Handler.DB.Model(ep).Update("secret", ep.Secret)
	return c.JSON(fiber.Map{"endpoint": faxEndpointViewOf(*ep), "secret": ep.Secret})
}

// TestFaxEndpoint sends a test to an email or webhook endpoint now and
// says how it went. Nothing is recorded on any fax.
func (fh *FaxHandler) TestFaxEndpoint(c *fiber.Ctx) error {
	ep, err := fh.findEndpoint(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Endpoint not found"})
	}
	tenantID := middleware.GetTenantID(c)
	now := time.Now()
	switch ep.EndpointType {
	case models.FaxEndpointWebhook:
		p := delivery.Payload{Event: "fax.test", CreatedAt: now, Legs: []delivery.LegInfo{},
			Fax: delivery.FaxInfo{UUID: "00000000-0000-0000-0000-000000000000", Direction: "inbound", Status: "complete",
				From: "+15555550123", To: "+15555550100", BoxName: "Test", Pages: 1, TransferredPages: 1, CreatedAt: now}}
		res := delivery.Post(ep.Endpoint, ep.Secret, p, 1, "", now)
		return c.JSON(fiber.Map{"ok": res.OK(), "status": res.Status, "detail": res.Detail})
	case models.FaxEndpointEmail:
		var tenant models.Tenant
		fh.Handler.DB.Select("id", "name", "settings").First(&tenant, tenantID)
		mailer := fh.Handler.EmailService.ForTenant(tenant.Settings)
		if mailer == nil {
			return c.JSON(fiber.Map{"ok": false, "detail": "No email server is set up"})
		}
		var sent, failed []string
		for _, a := range delivery.SplitAddresses(ep.Endpoint) {
			err := mailer.SendFiles(a, "Fax delivery test", "This is a test from CallSign: faxes for this endpoint will be delivered to this address.\n", nil)
			if err != nil {
				failed = append(failed, a+": "+err.Error())
			} else {
				sent = append(sent, a)
			}
		}
		detail := "Sent to " + strings.Join(sent, ", ")
		if len(failed) > 0 {
			detail = strings.Join(failed, "; ")
		}
		return c.JSON(fiber.Map{"ok": len(failed) == 0, "detail": detail})
	}
	return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "To test an extension, send a fax to the box"})
}

// SetFaxNotifySender sets when people who send faxes from a box are
// emailed: {"notify_sender": "failure" | "always" | "off"}.
func (fh *FaxHandler) SetFaxNotifySender(c *fiber.Ctx) error {
	id, _ := strconv.ParseUint(c.Params("boxId"), 10, 64)
	box, err := fh.faxBoxOf(middleware.GetTenantID(c), uint(id))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax box not found"})
	}
	var in struct {
		NotifySender string `json:"notify_sender"`
	}
	if c.BodyParser(&in) != nil || (in.NotifySender != "failure" && in.NotifySender != "always" && in.NotifySender != "off") {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "notify_sender must be failure, always or off"})
	}
	fh.Handler.DB.Model(box).Update("notify_sender", in.NotifySender)
	return c.JSON(fiber.Map{"notify_sender": in.NotifySender})
}

// RedeliverFax runs a finished fax's delivery again.
func (fh *FaxHandler) RedeliverFax(c *fiber.Ctx) error {
	job, err := fh.findFaxJob(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax job not found"})
	}
	event := delivery.EventFor(job)
	if event == "" {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "This fax has nothing to deliver yet"})
	}
	var box models.FaxBox
	if job.FaxBoxID == nil || fh.Handler.DB.First(&box, *job.FaxBoxID).Error != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "The fax box no longer exists"})
	}
	ds := delivery.Plan(fh.Handler.DB, job, &box, event, time.Now())
	if len(ds) == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "This fax box has nowhere to deliver to"})
	}
	return c.JSON(fiber.Map{"planned": len(ds)})
}

var docTokenRE = regexp.MustCompile(`^[0-9a-f]{48}$`)

// FaxDocument serves a fax document by a webhook's signed link. It needs
// no login: the link is the permission, and it expires.
func (fh *FaxHandler) FaxDocument(c *fiber.Ctx) error {
	tok := c.Params("token")
	if !docTokenRE.MatchString(tok) {
		return c.SendStatus(fiber.StatusNotFound)
	}
	var d models.FaxDelivery
	if fh.Handler.DB.Where("doc_token = ? AND doc_expires > ?", tok, time.Now()).First(&d).Error != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}
	var job models.FaxJob
	if fh.Handler.DB.First(&job, d.FaxJobID).Error != nil {
		return c.SendStatus(fiber.StatusNotFound)
	}
	if sent, err := fh.Handler.Pass.Home(c, job.TenantID); sent {
		return err
	}
	path := delivery.Document(&job)
	if path == "" {
		return c.SendStatus(fiber.StatusNotFound)
	}
	c.Set("Cache-Control", "private, no-store")
	c.Set("Content-Type", delivery.ContentType(path))
	return c.Download(path, fmt.Sprintf("fax-%d%s", job.ID, filepath.Ext(path)))
}

func firstNonEmptyStr(v ...string) string {
	for _, s := range v {
		if s != "" {
			return s
		}
	}
	return ""
}

func capitalizeFirst(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
