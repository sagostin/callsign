package handlers

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/fax/render"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Sending a fax is two steps: prepare (upload, render, preview) and send
// (to one or more numbers). The worker in the ESL fax module dials.

const (
	preparedTTL     = time.Hour
	maxFaxRecipient = 20
)

var faxNumberRE = regexp.MustCompile(`^\+?[0-9]{3,20}$`)

// renderer is shared by every request.
func (fh *FaxHandler) renderer() *render.Renderer {
	fh.renderOnce.Do(func() { fh.render = render.New() })
	return fh.render
}

// sendableBox is a fax box the request may send from: an enabled box of
// the tenant, and for a plain user one on their own extension.
func (fh *FaxHandler) sendableBox(c *fiber.Ctx, id uint) (*models.FaxBox, error) {
	tenantID := middleware.GetTenantID(c)
	q := fh.Handler.DB.Where("id = ? AND tenant_id = ? AND enabled = ?", id, tenantID, true)
	if middleware.GetRole(c) == models.RoleUser {
		ext := fh.Handler.callerExtension(c, tenantID)
		if ext == "" {
			return nil, gorm.ErrRecordNotFound
		}
		q = q.Where("extension = ?", ext)
	}
	var box models.FaxBox
	if err := q.First(&box).Error; err != nil {
		return nil, err
	}
	return &box, nil
}

// faxPageSize is the request's page size, else the tenant's country's
// paper: Letter in North America, A4 elsewhere.
func faxPageSize(db *gorm.DB, tenantID uint, asked string) render.Size {
	if asked != "" {
		return render.SizeFor(asked)
	}
	switch models.TenantCountry(db, tenantID).Code {
	case "US", "CA", "MX":
		return render.Letter
	}
	return render.A4
}

// renderError answers a render failure: the sender's own problem with its
// message, anything else as a server error.
func renderError(c *fiber.Ctx, err error) error {
	var ue *render.UserError
	switch {
	case errors.As(err, &ue):
		return c.Status(ue.Status).JSON(fiber.Map{"error": ue.Msg})
	case errors.Is(err, render.ErrNoGhostscript):
		return c.Status(fiber.StatusServiceUnavailable).JSON(fiber.Map{"error": "Fax sending isn't available: the server can't render documents"})
	}
	return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "The document couldn't be turned into a fax"})
}

// prepareFromForm renders the request's uploaded files (form fields
// "file" or "files") and cover page fields into a new prepared document.
func (fh *FaxHandler) prepareFromForm(c *fiber.Ctx) (*models.FaxPrepared, error) {
	tenantID := middleware.GetTenantID(c)
	form, err := c.MultipartForm()
	if err != nil {
		return nil, &render.UserError{Status: 400, Msg: "Upload the document as a form"}
	}
	files := append(form.File["files"], form.File["file"]...)
	if len(files) == 0 {
		return nil, &render.UserError{Status: 400, Msg: "Add a document to send"}
	}
	var total int64
	var inputs []render.Input
	var names []string
	for _, fh := range files {
		total += fh.Size
		if total > render.MaxUploadBytes {
			return nil, &render.UserError{Status: 413, Msg: fmt.Sprintf("Documents can be at most %d MB in all", render.MaxUploadBytes>>20)}
		}
		f, err := fh.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, render.MaxUploadBytes+1))
		f.Close()
		if err != nil {
			return nil, err
		}
		name := filepath.Base(fh.Filename)
		inputs = append(inputs, render.Input{Name: name, Data: data})
		names = append(names, name)
	}

	val := func(k string) string { return strings.TrimSpace(c.FormValue(k)) }
	cover := &render.Cover{
		To: val("cover_to"), ToNumber: val("to"), From: val("cover_from"),
		Subject: val("cover_subject"), Comments: val("cover_comments"),
		Date: time.Now().In(models.TenantLocation(fh.Handler.DB, middleware.GetTenantID(c))),
	}
	if id, _ := strconv.ParseUint(val("fax_box_id"), 10, 64); id > 0 {
		if box, err := fh.sendableBox(c, uint(id)); err == nil {
			cover.FromNumber = box.DID
			if cover.From == "" && !cover.Empty() {
				cover.From = box.CallerIDName
			}
		}
	}
	if strings.Contains(cover.ToNumber, ",") {
		cover.ToNumber = "" // several recipients: no single number to print
	}
	cover.Clip()
	if val("cover") == "false" {
		cover = nil
	}

	id := uuid.New()
	dir := filepath.Join(esl.FaxRoot, fmt.Sprint(tenantID), "prepared", id.String())
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	size := faxPageSize(fh.Handler.DB, tenantID, val("page_size"))
	res, err := fh.renderer().Render(c.Context(), dir, inputs, render.Options{Size: size, Fit: val("fit"), Cover: cover})
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	p := models.FaxPrepared{
		UUID: id, TenantID: tenantID, UserID: middleware.GetUserID(c), Dir: dir,
		Pages: res.Pages, PageSize: size.Name, Names: strings.Join(names, ", "),
		HasCover: res.HasCover, ExpiresAt: time.Now().Add(preparedTTL),
	}
	if cover != nil {
		p.Subject = cover.Subject
	}
	if err := fh.Handler.DB.Create(&p).Error; err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return &p, nil
}

// preparedView adds the preview URLs.
func preparedView(p *models.FaxPrepared) fiber.Map {
	pages := make([]string, p.Pages)
	for i := range pages {
		pages[i] = fmt.Sprintf("/api/fax/prepared/%s/pages/%d", p.UUID, i+1)
	}
	return fiber.Map{"prepared": p, "previews": pages}
}

// PrepareFax renders uploaded documents (and a cover page) into a fax and
// returns its page previews, to check before sending.
// POST /api/fax/prepare (multipart: files, fax_box_id, to, cover_*,
// page_size, fit)
func (fh *FaxHandler) PrepareFax(c *fiber.Ctx) error {
	p, err := fh.prepareFromForm(c)
	if err != nil {
		return renderError(c, err)
	}
	return c.JSON(preparedView(p))
}

// findPrepared loads a prepared document of the request's user.
func (fh *FaxHandler) findPrepared(c *fiber.Ctx, id string) (*models.FaxPrepared, error) {
	uid, err := uuid.Parse(id)
	if err != nil {
		return nil, err
	}
	var p models.FaxPrepared
	err = fh.Handler.DB.Where("uuid = ? AND tenant_id = ? AND user_id = ? AND expires_at > ?",
		uid, middleware.GetTenantID(c), middleware.GetUserID(c), time.Now()).First(&p).Error
	return &p, err
}

// PreparedPage returns one page preview.
// GET /api/fax/prepared/:id/pages/:n
func (fh *FaxHandler) PreparedPage(c *fiber.Ctx) error {
	p, err := fh.findPrepared(c, c.Params("id"))
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "This preview has expired; prepare the fax again"})
	}
	n, _ := strconv.Atoi(c.Params("n"))
	if n < 1 || n > p.Pages {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "No such page"})
	}
	c.Set("Content-Type", "image/png")
	c.Set("Cache-Control", "private, max-age=3600")
	return c.SendFile(filepath.Join(p.Dir, fmt.Sprintf("page-%03d.png", n)))
}

// parseRecipients splits "to" (a list or text separated by commas,
// semicolons, spaces or new lines) into distinct fax numbers, ignoring
// punctuation people type in numbers.
func parseRecipients(raw []string) ([]string, error) {
	seen := map[string]bool{}
	var out []string
	for _, r := range raw {
		for _, part := range strings.FieldsFunc(r, func(c rune) bool { return c == ',' || c == ';' || c == '\n' }) {
			n := strings.Map(func(c rune) rune {
				if c == '+' || (c >= '0' && c <= '9') {
					return c
				}
				if strings.ContainsRune(" -().\t", c) {
					return -1
				}
				return 'x'
			}, part)
			if n == "" {
				continue
			}
			if !faxNumberRE.MatchString(n) {
				return nil, fmt.Errorf("%q isn't a fax number", strings.TrimSpace(part))
			}
			if !seen[n] {
				seen[n] = true
				out = append(out, n)
			}
		}
	}
	if len(out) == 0 {
		return nil, errors.New("Add a number to send the fax to")
	}
	if len(out) > maxFaxRecipient {
		return nil, fmt.Errorf("A fax can go to at most %d numbers at once", maxFaxRecipient)
	}
	return out, nil
}

// queueFax creates one queued job per recipient, each with its own copy
// of the fax.
func (fh *FaxHandler) queueFax(c *fiber.Ctx, box *models.FaxBox, tiff, pdf string, pages int, subject string, to []string, source string) ([]models.FaxJob, error) {
	tenantID := middleware.GetTenantID(c)
	userID := middleware.GetUserID(c)
	dir := filepath.Join(esl.FaxRoot, fmt.Sprint(tenantID), box.UUID.String(), "outbox")
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, err
	}
	now := time.Now()
	var jobs []models.FaxJob
	err := fh.Handler.DB.Transaction(func(tx *gorm.DB) error {
		for _, n := range to {
			id := uuid.New()
			job := models.FaxJob{
				UUID: id, TenantID: tenantID, FaxBoxID: &box.ID, Direction: "outbound",
				CallerNumber: box.DID, CalleeNumber: n, CallerIDName: box.CallerIDName, Header: box.Header,
				Status: models.FaxStatusQueued, Phase: "QUEUED", Pages: pages, MaxRetries: 3,
				StartedAt: &now, SourceType: source, Subject: subject,
				FileName: filepath.Join(dir, id.String()+".tif"),
			}
			if userID > 0 {
				job.SentBy = &userID
			}
			if err := copyFile(tiff, job.FileName); err != nil {
				return err
			}
			if pdf != "" {
				job.PDFFileName = filepath.Join(dir, id.String()+".pdf")
				if err := copyFile(pdf, job.PDFFileName); err != nil {
					return err
				}
			}
			if st, err := os.Stat(job.FileName); err == nil {
				job.FileSize = st.Size()
			}
			if err := tx.Create(&job).Error; err != nil {
				return err
			}
			jobs = append(jobs, job)
		}
		return nil
	})
	if err != nil {
		for _, j := range jobs {
			os.Remove(j.FileName)
			os.Remove(j.PDFFileName)
		}
		return nil, err
	}
	return jobs, nil
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

// sendView is the answer to a send: the queued jobs.
func sendView(jobs []models.FaxJob) fiber.Map {
	out := make([]fiber.Map, 0, len(jobs))
	for _, j := range jobs {
		out = append(out, fiber.Map{"id": j.ID, "uuid": j.UUID, "to": j.CalleeNumber, "pages": j.Pages, "status": j.Status})
	}
	msg := "Fax queued"
	if len(jobs) == 1 {
		msg += " to " + jobs[0].CalleeNumber
	} else if len(jobs) > 1 {
		msg = fmt.Sprintf("Fax queued to %d numbers", len(jobs))
	}
	return fiber.Map{"message": msg, "jobs": out}
}

// SendFax queues a fax. With JSON {prepared_id, fax_box_id, to} it sends
// a prepared document; a multipart request with files, fax_box_id and to
// prepares and sends in one step (for API clients).
// POST /api/fax/send
func (fh *FaxHandler) SendFax(c *fiber.Ctx) error {
	multipart := strings.HasPrefix(string(c.Request().Header.ContentType()), "multipart/")
	var req struct {
		PreparedID string      `json:"prepared_id"`
		FaxBoxID   uint        `json:"fax_box_id"`
		To         interface{} `json:"to"`
	}
	if multipart {
		id, _ := strconv.ParseUint(c.FormValue("fax_box_id"), 10, 64)
		req.FaxBoxID = uint(id)
		req.To = c.FormValue("to")
	} else if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}

	box, err := fh.sendableBox(c, req.FaxBoxID)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Choose a fax box you can send from"})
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
	to, err := parseRecipients(raw)
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	var p *models.FaxPrepared
	source := "portal"
	if multipart {
		if p, err = fh.prepareFromForm(c); err != nil {
			return renderError(c, err)
		}
		source = "api"
	} else if p, err = fh.findPrepared(c, req.PreparedID); err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "This fax has expired; prepare it again"})
	}

	jobs, err := fh.queueFax(c, box, filepath.Join(p.Dir, "fax.tif"), filepath.Join(p.Dir, "doc.pdf"), p.Pages, p.Subject, to, source)
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not queue the fax"})
	}
	// Sent: the prepared copy isn't needed any more.
	os.RemoveAll(p.Dir)
	fh.Handler.DB.Delete(p)
	return c.Status(fiber.StatusAccepted).JSON(sendView(jobs))
}

// CancelFax stops a queued or sending fax. A call in progress is hung up.
// POST /api/fax/jobs/:jobId/cancel
func (fh *FaxHandler) CancelFax(c *fiber.Ctx) error {
	job, err := fh.findFaxJob(c)
	if err != nil || job.Direction != "outbound" {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax job not found"})
	}
	active := []string{models.FaxStatusQueued, models.FaxStatusRetry, models.FaxStatusSending}
	res := fh.Handler.DB.Model(&models.FaxJob{}).Where("id = ? AND status IN ?", job.ID, active).
		Updates(map[string]interface{}{"status": models.FaxStatusCancelled, "next_retry_at": nil, "last_error": "Cancelled"})
	if res.RowsAffected == 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "This fax has already finished"})
	}
	if job.Status == models.FaxStatusSending && job.CallUUID != nil && fh.Handler.ESLManager != nil {
		fh.Handler.ESLManager.API("uuid_kill " + job.CallUUID.String() + " ORIGINATOR_CANCEL")
	} else {
		fh.Handler.DB.Model(&models.FaxJob{}).Where("id = ?", job.ID).Updates(map[string]interface{}{"phase": "DONE", "completed_at": time.Now()})
	}
	return c.JSON(fiber.Map{"message": "Fax cancelled"})
}

// RetryFax sends a failed or cancelled fax again, with a fresh set of
// attempts.
// POST /api/fax/jobs/:jobId/retry
func (fh *FaxHandler) RetryFax(c *fiber.Ctx) error {
	job, err := fh.findFaxJob(c)
	if err != nil || job.Direction != "outbound" {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax job not found"})
	}
	if _, err := os.Stat(job.FileName); err != nil {
		return c.Status(fiber.StatusGone).JSON(fiber.Map{"error": "The fax document is no longer stored; send it again"})
	}
	res := fh.Handler.DB.Model(&models.FaxJob{}).
		Where("id = ? AND status IN ?", job.ID, []string{models.FaxStatusFailed, models.FaxStatusCancelled}).
		Updates(map[string]interface{}{
			"status": models.FaxStatusQueued, "phase": "QUEUED", "attempts": 0, "next_retry_at": nil,
			"claimed_until": nil, "last_error": "", "completed_at": nil, "success": false,
		})
	if res.RowsAffected == 0 {
		return c.Status(fiber.StatusConflict).JSON(fiber.Map{"error": "Only a failed or cancelled fax can be sent again"})
	}
	return c.JSON(fiber.Map{"message": "Fax queued again", "job_id": job.ID})
}

// ForwardFax sends a fax already in the system (received or sent) to
// more numbers, from a box the user may send from.
// POST /api/fax/jobs/:jobId/forward {fax_box_id, to}
func (fh *FaxHandler) ForwardFax(c *fiber.Ctx) error {
	job, err := fh.findFaxJob(c)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Fax job not found"})
	}
	var req struct {
		FaxBoxID uint   `json:"fax_box_id"`
		To       string `json:"to"`
	}
	if err := c.BodyParser(&req); err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	box, err := fh.sendableBox(c, req.FaxBoxID)
	if err != nil {
		return c.Status(fiber.StatusNotFound).JSON(fiber.Map{"error": "Choose a fax box you can send from"})
	}
	to, err := parseRecipients([]string{req.To})
	if err != nil {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}
	if job.Pages == 0 {
		return c.Status(fiber.StatusBadRequest).JSON(fiber.Map{"error": "This fax has no pages to forward"})
	}
	if _, err := os.Stat(job.FileName); err != nil {
		return c.Status(fiber.StatusGone).JSON(fiber.Map{"error": "The fax document is no longer stored"})
	}
	pdf := job.PDFFileName
	if pdf != "" {
		if _, err := os.Stat(pdf); err != nil {
			pdf = ""
		}
	}
	jobs, err := fh.queueFax(c, box, job.FileName, pdf, job.Pages, job.Subject, to, "forward")
	if err != nil {
		return c.Status(fiber.StatusInternalServerError).JSON(fiber.Map{"error": "Could not queue the fax"})
	}
	return c.Status(fiber.StatusAccepted).JSON(sendView(jobs))
}
