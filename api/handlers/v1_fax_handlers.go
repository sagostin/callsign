package handlers

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/fax/delivery"
	"callsign/services/fax/outbox"
	"callsign/services/fax/render"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// The public fax API (/api/v1/faxes), for API keys with the faxes:send
// and faxes:read scopes. It has its own request and answer shapes, so the
// portal's API can change without breaking integrations.

// V1Fax is a fax as the public API shows it.
type V1Fax struct {
	ID               string     `json:"id"`
	Direction        string     `json:"direction"` // inbound, outbound
	Status           string     `json:"status"`
	FaxBoxID         *uint      `json:"fax_box_id"`
	From             string     `json:"from"`
	To               string     `json:"to"`
	Subject          string     `json:"subject,omitempty"`
	Pages            int        `json:"pages"`
	TransferredPages int        `json:"transferred_pages"`
	Attempts         int        `json:"attempts"`
	MaxAttempts      int        `json:"max_attempts"`
	Error            string     `json:"error,omitempty"`
	Result           string     `json:"result,omitempty"`
	RemoteID         string     `json:"remote_id,omitempty"`
	Rate             uint       `json:"rate,omitempty"`
	ECM              bool       `json:"ecm"`
	Source           string     `json:"source,omitempty"`
	CreatedAt        time.Time  `json:"created_at"`
	NextAttemptAt    *time.Time `json:"next_attempt_at,omitempty"`
	CompletedAt      *time.Time `json:"completed_at,omitempty"`
	DocumentURL      string     `json:"document_url,omitempty"`
}

func v1Fax(j *models.FaxJob) V1Fax {
	f := V1Fax{
		ID: j.UUID.String(), Direction: j.Direction, Status: j.Status, FaxBoxID: j.FaxBoxID,
		From: j.CallerNumber, To: j.CalleeNumber, Subject: j.Subject, Pages: j.Pages,
		TransferredPages: j.TransferredPages, Attempts: j.Attempts, MaxAttempts: j.MaxRetries,
		Error: j.LastError, Result: j.ResultText, RemoteID: j.RemoteID, Rate: j.TransferRate, ECM: j.ECM,
		Source: j.SourceType, CreatedAt: j.CreatedAt, NextAttemptAt: j.NextRetryAt, CompletedAt: j.CompletedAt,
	}
	if j.FileName != "" || j.PDFFileName != "" {
		f.DocumentURL = "/api/v1/faxes/" + f.ID + "/document"
	}
	return f
}

// V1FaxBox is a fax box as the public API shows it.
type V1FaxBox struct {
	ID           uint   `json:"id"`
	Name         string `json:"name"`
	Number       string `json:"number"`
	CallerIDName string `json:"caller_id_name,omitempty"`
}

// keyFaxBoxes is the boxes the request's key is limited to (nil: all).
func keyFaxBoxes(c *fiber.Ctx) []uint {
	k := middleware.GetAPIKey(c)
	if k == nil || len(k.Constraints) == 0 {
		return nil
	}
	var cons models.APIKeyConstraints
	if json.Unmarshal(k.Constraints, &cons) != nil {
		return []uint{} // unreadable limits allow nothing
	}
	return cons.FaxBoxes
}

// v1Jobs is the faxes the request's key may see.
func (fh *FaxHandler) v1Jobs(c *fiber.Ctx) *gorm.DB {
	q := fh.Handler.DB.Model(&models.FaxJob{}).Where("tenant_id = ?", middleware.GetTenantID(c))
	if boxes := keyFaxBoxes(c); boxes != nil {
		q = q.Where("fax_box_id IN ?", append([]uint{0}, boxes...))
	}
	return q
}

func (fh *FaxHandler) v1Job(c *fiber.Ctx) (*models.FaxJob, error) {
	id, err := uuid.Parse(c.Params("id"))
	if err != nil {
		return nil, err
	}
	var job models.FaxJob
	err = fh.v1Jobs(c).Where("uuid = ?", id).First(&job).Error
	return &job, err
}

// V1ListFaxBoxes lists the enabled fax boxes the key may use.
// GET /api/v1/fax-boxes
func (fh *FaxHandler) V1ListFaxBoxes(c *fiber.Ctx) error {
	q := fh.Handler.DB.Where("tenant_id = ? AND enabled = ?", middleware.GetTenantID(c), true)
	if boxes := keyFaxBoxes(c); boxes != nil {
		q = q.Where("id IN ?", append([]uint{0}, boxes...))
	}
	var boxes []models.FaxBox
	q.Order("name").Find(&boxes)
	out := make([]V1FaxBox, 0, len(boxes))
	for _, b := range boxes {
		out = append(out, V1FaxBox{ID: b.ID, Name: b.Name, Number: b.DID, CallerIDName: b.CallerIDName})
	}
	return c.JSON(fiber.Map{"data": out})
}

// v1MaxLimit is the most items one page of a list holds.
const v1MaxLimit = 100

// V1ListFaxes lists faxes, newest first. Filters: direction, status,
// fax_box_id, since (RFC 3339); paging: limit (1-100, default 25) and
// cursor (next_cursor from the last page).
// GET /api/v1/faxes
func (fh *FaxHandler) V1ListFaxes(c *fiber.Ctx) error {
	q := fh.v1Jobs(c)
	if d := c.Query("direction"); d != "" {
		if d != "inbound" && d != "outbound" {
			return middleware.Problem(c, 400, "invalid_parameter", "direction must be inbound or outbound")
		}
		q = q.Where("direction = ?", d)
	}
	if s := c.Query("status"); s != "" {
		q = q.Where("status IN ?", strings.Split(s, ","))
	}
	if b := c.Query("fax_box_id"); b != "" {
		id, err := strconv.ParseUint(b, 10, 64)
		if err != nil {
			return middleware.Problem(c, 400, "invalid_parameter", "fax_box_id must be a number")
		}
		q = q.Where("fax_box_id = ?", id)
	}
	if s := c.Query("since"); s != "" {
		t, err := time.Parse(time.RFC3339, s)
		if err != nil {
			return middleware.Problem(c, 400, "invalid_parameter", "since must be an RFC 3339 time, such as 2026-12-01T00:00:00Z")
		}
		q = q.Where("created_at >= ?", t)
	}
	limit := c.QueryInt("limit", 25)
	if limit < 1 || limit > v1MaxLimit {
		return middleware.Problem(c, 400, "invalid_parameter", fmt.Sprintf("limit must be between 1 and %d", v1MaxLimit))
	}
	if cur := c.Query("cursor"); cur != "" {
		id, err := decodeCursor(cur)
		if err != nil {
			return middleware.Problem(c, 400, "invalid_cursor", "The cursor isn't valid; start again without one")
		}
		q = q.Where("id < ?", id)
	}
	var jobs []models.FaxJob
	if err := q.Order("id DESC").Limit(limit + 1).Find(&jobs).Error; err != nil {
		return middleware.Problem(c, 500, "server_error", "The faxes couldn't be read")
	}
	next := ""
	if len(jobs) > limit {
		jobs = jobs[:limit]
		next = encodeCursor(jobs[limit-1].ID)
	}
	out := make([]V1Fax, 0, len(jobs))
	for i := range jobs {
		out = append(out, v1Fax(&jobs[i]))
	}
	return c.JSON(fiber.Map{"data": out, "next_cursor": next})
}

func encodeCursor(id uint) string {
	return base64.RawURLEncoding.EncodeToString([]byte("fax:" + strconv.FormatUint(uint64(id), 10)))
}

func decodeCursor(s string) (uint, error) {
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || !strings.HasPrefix(string(b), "fax:") {
		return 0, errors.New("bad cursor")
	}
	id, err := strconv.ParseUint(string(b[4:]), 10, 64)
	return uint(id), err
}

// V1GetFax returns one fax.
// GET /api/v1/faxes/:id
func (fh *FaxHandler) V1GetFax(c *fiber.Ctx) error {
	job, err := fh.v1Job(c)
	if err != nil {
		return middleware.Problem(c, 404, "not_found", "No such fax")
	}
	return c.JSON(v1Fax(job))
}

// V1FaxDocument returns a fax's document: PDF by default, or the TIFF
// that was sent or received with ?format=tiff.
// GET /api/v1/faxes/:id/document
func (fh *FaxHandler) V1FaxDocument(c *fiber.Ctx) error {
	job, err := fh.v1Job(c)
	if err != nil {
		return middleware.Problem(c, 404, "not_found", "No such fax")
	}
	var path string
	switch c.Query("format", "pdf") {
	case "pdf":
		path = delivery.Document(job)
		if !strings.HasSuffix(strings.ToLower(path), ".pdf") {
			path = "" // only the TIFF is stored
		}
	case "tiff":
		if _, err := os.Stat(job.FileName); err == nil {
			path = job.FileName
		}
	default:
		return middleware.Problem(c, 400, "invalid_parameter", "format must be pdf or tiff")
	}
	if path == "" {
		return middleware.Problem(c, 410, "document_gone", "The document isn't stored (yet, or any more)")
	}
	c.Set("Content-Type", delivery.ContentType(path))
	c.Set("Content-Disposition", fmt.Sprintf(`attachment; filename="fax-%s%s"`, job.UUID, filepath.Ext(path)))
	return c.SendFile(path)
}

// V1CancelFax stops an outbound fax that hasn't finished.
// POST /api/v1/faxes/:id/cancel
func (fh *FaxHandler) V1CancelFax(c *fiber.Ctx) error {
	job, err := fh.v1Job(c)
	if err != nil || job.Direction != "outbound" {
		return middleware.Problem(c, 404, "not_found", "No such outbound fax")
	}
	if !fh.cancelJob(job) {
		return middleware.Problem(c, 409, "already_finished", "The fax has already finished")
	}
	fh.Handler.DB.First(job, job.ID)
	return c.JSON(v1Fax(job))
}

// v1SendRequest is a JSON send. A multipart send has the same fields
// (cover_to, cover_from, cover_subject, cover_comments for the cover)
// with the documents as "files".
type v1SendRequest struct {
	FaxBoxID  uint        `json:"fax_box_id"`
	To        interface{} `json:"to"` // a list, or text separated by commas
	Documents []struct {
		Filename      string `json:"filename"`
		ContentBase64 string `json:"content_base64"`
	} `json:"documents"`
	Cover *struct {
		To       string `json:"to"`
		From     string `json:"from"`
		Subject  string `json:"subject"`
		Comments string `json:"comments"`
	} `json:"cover"`
	PageSize string `json:"page_size"` // letter, a4; default: the tenant's country's
	Fit      string `json:"fit"`
}

// V1SendFax renders documents (and an optional cover page) and queues the
// fax to each number. It answers 202 with one fax per number.
// POST /api/v1/faxes
func (fh *FaxHandler) V1SendFax(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	var req v1SendRequest
	var inputs []render.Input
	if strings.HasPrefix(string(c.Request().Header.ContentType()), "multipart/") {
		form, err := c.MultipartForm()
		if err != nil {
			return middleware.Problem(c, 400, "invalid_request", "The form can't be read")
		}
		val := func(k string) string { return strings.TrimSpace(c.FormValue(k)) }
		id, _ := strconv.ParseUint(val("fax_box_id"), 10, 64)
		req.FaxBoxID, req.To, req.PageSize, req.Fit = uint(id), val("to"), val("page_size"), val("fit")
		if val("cover_to")+val("cover_from")+val("cover_subject")+val("cover_comments") != "" {
			req.Cover = &struct {
				To       string `json:"to"`
				From     string `json:"from"`
				Subject  string `json:"subject"`
				Comments string `json:"comments"`
			}{val("cover_to"), val("cover_from"), val("cover_subject"), val("cover_comments")}
		}
		var total int64
		for _, f := range append(form.File["files"], form.File["file"]...) {
			if total += f.Size; total > render.MaxUploadBytes {
				return middleware.Problem(c, 413, "too_large", fmt.Sprintf("Documents can be at most %d MB in all", render.MaxUploadBytes>>20))
			}
			r, err := f.Open()
			if err != nil {
				return middleware.Problem(c, 400, "invalid_request", "A file can't be read")
			}
			data, err := io.ReadAll(io.LimitReader(r, render.MaxUploadBytes+1))
			r.Close()
			if err != nil {
				return middleware.Problem(c, 400, "invalid_request", "A file can't be read")
			}
			inputs = append(inputs, render.Input{Name: filepath.Base(f.Filename), Data: data})
		}
	} else {
		if err := json.Unmarshal(c.Body(), &req); err != nil {
			return middleware.Problem(c, 400, "invalid_request", "Send JSON or a multipart form")
		}
		var total int
		for i, d := range req.Documents {
			data, err := base64.StdEncoding.DecodeString(d.ContentBase64)
			if err != nil {
				return middleware.Problem(c, 400, "invalid_document", fmt.Sprintf("documents[%d].content_base64 isn't base64", i))
			}
			if total += len(data); total > render.MaxUploadBytes {
				return middleware.Problem(c, 413, "too_large", fmt.Sprintf("Documents can be at most %d MB in all", render.MaxUploadBytes>>20))
			}
			name := filepath.Base(strings.TrimSpace(d.Filename))
			if name == "" || name == "." {
				return middleware.Problem(c, 400, "invalid_document", fmt.Sprintf("documents[%d] needs a filename, such as contract.pdf", i))
			}
			inputs = append(inputs, render.Input{Name: name, Data: data})
		}
	}
	if len(inputs) == 0 {
		return middleware.Problem(c, 400, "no_document", "Add a document to send")
	}

	if boxes := keyFaxBoxes(c); boxes != nil && !containsUint(boxes, req.FaxBoxID) {
		return middleware.Problem(c, 403, "out_of_scope", "The API key can't send from this fax box")
	}
	var box models.FaxBox
	if err := fh.Handler.DB.Where("id = ? AND tenant_id = ? AND enabled = ?", req.FaxBoxID, tenantID, true).First(&box).Error; err != nil {
		return middleware.Problem(c, 404, "fax_box_not_found", "No enabled fax box with that fax_box_id; see GET /api/v1/fax-boxes")
	}
	var raw []string
	switch v := req.To.(type) {
	case string:
		raw = []string{v}
	case []interface{}:
		for _, x := range v {
			if s, ok := x.(string); ok {
				raw = append(raw, s)
			}
		}
	}
	to, err := outbox.ParseRecipients(raw)
	if err != nil {
		return middleware.Problem(c, 400, "invalid_recipient", err.Error())
	}

	var cover *render.Cover
	if req.Cover != nil {
		cv := render.Cover{
			To: req.Cover.To, From: req.Cover.From, Subject: req.Cover.Subject, Comments: req.Cover.Comments,
			FromNumber: box.DID, Date: time.Now().In(models.TenantLocation(fh.Handler.DB, tenantID)),
		}
		if cv.From == "" {
			cv.From = box.CallerIDName
		}
		if len(to) == 1 {
			cv.ToNumber = to[0]
		}
		cv.Clip()
		cover = &cv
	}
	dir := filepath.Join(esl.FaxRoot, fmt.Sprint(tenantID), "prepared", uuid.NewString())
	if err := os.MkdirAll(dir, 0755); err != nil {
		return middleware.Problem(c, 500, "server_error", "The fax couldn't be prepared")
	}
	defer os.RemoveAll(dir)
	res, err := fh.renderer().Render(c.Context(), dir, inputs, render.Options{Size: faxPageSize(fh.Handler.DB, tenantID, req.PageSize), Fit: req.Fit, Cover: cover})
	if err != nil {
		var ue *render.UserError
		switch {
		case errors.As(err, &ue):
			return middleware.Problem(c, ue.Status, "invalid_document", ue.Msg)
		case errors.Is(err, render.ErrNoGhostscript):
			return middleware.Problem(c, 503, "rendering_unavailable", "The server can't render documents right now")
		}
		return middleware.Problem(c, 500, "server_error", "The document couldn't be turned into a fax")
	}
	subject := ""
	if cover != nil {
		subject = cover.Subject
	}
	key := middleware.GetAPIKey(c)
	src := outbox.Source{Type: "api"}
	if key != nil {
		src.ID = key.Name + " (" + key.Prefix + ")"
	}
	jobs, err := outbox.Queue(fh.Handler.DB, &box, outbox.Doc{TIFF: res.TIFF, PDF: res.PDF, Pages: res.Pages, Subject: subject}, to, src)
	if err != nil {
		return middleware.Problem(c, 500, "server_error", "The fax couldn't be queued")
	}
	out := make([]V1Fax, 0, len(jobs))
	for i := range jobs {
		out = append(out, v1Fax(&jobs[i]))
	}
	return c.Status(fiber.StatusAccepted).JSON(fiber.Map{"data": out})
}

func containsUint(list []uint, v uint) bool {
	for _, x := range list {
		if x == v {
			return true
		}
	}
	return false
}
