package handlers

import (
	"encoding/csv"
	"errors"
	"fmt"
	"net/http"

	"callsign/handlers/freeswitch"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"
	"callsign/services/events"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// noteInput is a note as it's sent: its text and result, and the version it
// was written over.
type noteInput struct {
	Result  string `json:"result"`
	Note    string `json:"note"`
	Version int    `json:"version"`
	Pass    string `json:"pass"` // models.NotePass
}

// GetCallResults lists the ways a call can turn out.
// GET /api/cdr/results, /api/extension/portal/call-results
func (h *Handler) GetCallResults(c *fiber.Ctx) error {
	list, err := models.CallResults(h.DB, middleware.GetTenantID(c))
	if err != nil {
		h.logError("CDR", "GetCallResults: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't load the results"})
	}
	return c.JSON(fiber.Map{"data": list})
}

// SaveCallResults replaces the list. PUT /api/cdr/results
func (h *Handler) SaveCallResults(c *fiber.Ctx) error {
	var in struct {
		Results []models.CallResult `json:"results"`
	}
	if err := c.BodyParser(&in); err != nil || in.Results == nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "results must be a list"})
	}
	for i := range in.Results {
		in.Results[i].TenantID = 0
	}
	if err := models.SaveCallResults(h.DB, middleware.GetTenantID(c), in.Results); err != nil {
		return h.noteFailed(c, err)
	}
	return h.GetCallResults(c)
}

// noteFailed answers what went wrong: the database, or what was sent.
func (h *Handler) noteFailed(c *fiber.Ctx, err error) error {
	var problem models.NoteProblem
	if !errors.As(err, &problem) {
		h.logError("CDR", "Call note: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't save it"})
	}
	return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
}

// saveNote stores a note, and tells the tenant's systems when the call has
// ended. Until then it goes out with the call's record.
func (h *Handler) saveNote(c *fiber.Ctx, call uuid.UUID, in noteInput, by string) error {
	tenantID := middleware.GetTenantID(c)
	before, err := models.CallNoteOf(h.DB, tenantID, call)
	if err != nil {
		return h.noteFailed(c, err)
	}
	n, err := models.SaveCallNote(h.DB, models.CallNote{TenantID: tenantID, CallUUID: call,
		Result: in.Result, Note: in.Note, Version: in.Version, By: by})
	if errors.Is(err, models.ErrNoteChanged) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Someone else changed this note in the meantime", "code": "changed", "data": n})
	}
	if err != nil {
		return h.noteFailed(c, err)
	}
	if n.Version != before.Version {
		// The record is looked for after the note is stored, and read the
		// other way round when it's made: one of the two has both.
		var r models.CallRecord
		if h.DB.Where("tenant_id = ? AND uuid = ?", tenantID, call).Limit(1).Find(&r).RowsAffected > 0 {
			freeswitch.PublishCDR(h.DB, &r, events.CallUpdated)
		}
	}
	return c.JSON(fiber.Map{"data": n})
}

// SetCallNote writes a call's note, for an admin. PUT /api/cdr/:id/note
func (h *Handler) SetCallNote(c *fiber.Ctx) error {
	id, err := c.ParamsInt("id")
	var in noteInput
	if err != nil || id < 1 || c.BodyParser(&in) != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	var r models.CallRecord
	if err := h.DB.Select("id", "uuid").Where("id = ? AND tenant_id = ?", id, middleware.GetTenantID(c)).First(&r).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call record not found"})
	}
	by := ""
	if claims := middleware.GetClaims(c); claims != nil {
		by = claims.Username
	}
	return h.saveNote(c, r.UUID, in, by)
}

// GetMyCallNote is the note of the call the caller's softphone is on, and the
// pass to write it with, also after they have left the call.
// GET /api/extension/portal/call-note?sip_call_id=
func (h *Handler) GetMyCallNote(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	// By uuid, an admin could name a call that isn't theirs.
	if c.Query("sip_call_id") == "" || c.Query("uuid") != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "sip_call_id is required"})
	}
	leg, _, tenantID, status, err := h.liveLeg(c)
	if err != nil {
		return c.Status(status).JSON(fiber.Map{"error": err.Error()})
	}
	call, err := uuid.Parse(esl.GetLegInfo(h.ESLManager, leg).CallUUID())
	if err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call not found"})
	}
	n, err := models.CallNoteOf(h.DB, tenantID, call)
	if err != nil {
		return h.noteFailed(c, err)
	}
	return c.JSON(fiber.Map{"data": n, "pass": models.NotePass(tenantID, ext.Extension, call)})
}

// SetMyCallNote writes the note of one of the caller's own calls.
// PUT /api/extension/portal/call-note/:uuid
func (h *Handler) SetMyCallNote(c *fiber.Ctx) error {
	ext, ok := h.resolveExtension(c)
	if !ok {
		return nil
	}
	call, err := uuid.Parse(c.Params("uuid"))
	var in noteInput
	if err != nil || c.BodyParser(&in) != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request payload"})
	}
	tenantID := middleware.GetTenantID(c)
	if !models.NotePassFits(in.Pass, tenantID, ext.Extension, call) {
		_, err := models.ExtensionCall(h.DB, tenantID, ext.Extension, call)
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Call not found"})
		}
		if err != nil {
			return h.noteFailed(c, err)
		}
	}
	by := ext.Extension
	if name := ext.EffectiveCallerIDName; name != "" && name != by {
		by = name + " (" + by + ")"
	}
	return h.saveNote(c, call, in, by)
}

// CallResultRow is how many calls turned out one way.
type CallResultRow struct {
	Result string `json:"result"`
	Calls  int64  `json:"calls"`
	Talk   int64  `json:"talk_sec"`
}

// results counts the range's calls by result. Results nobody used are there
// with none, and "" is the calls without one.
func (r reportRange) results(db *gorm.DB) ([]CallResultRow, error) {
	var sums []struct {
		Outcome string
		Calls   int64
		Talk    float64
	}
	if err := r.calls(db).Joins("LEFT JOIN (SELECT call_uuid, result FROM call_notes WHERE tenant_id = ?) AS n ON n.call_uuid = call_records.uuid", r.tenant).
		Select("COALESCE(n.result, '') AS outcome, COUNT(*) AS calls, " + talkTime(db) + " AS talk").
		Group("outcome").Order("calls DESC, outcome").Scan(&sums).Error; err != nil {
		return nil, err
	}
	list, err := models.CallResults(db, r.tenant)
	if err != nil {
		return nil, err
	}
	out, seen := []CallResultRow{}, map[string]bool{}
	for _, s := range sums {
		seen[s.Outcome] = true
		out = append(out, CallResultRow{s.Outcome, s.Calls, int64(s.Talk + 0.5)})
	}
	for _, l := range list {
		if !seen[l.Name] {
			out = append(out, CallResultRow{Result: l.Name})
		}
	}
	return out, nil
}

// GetCallResultsReport: GET /api/reports/call-results
func (h *Handler) GetCallResultsReport(c *fiber.Ctx) error {
	r := h.reportRange(c)
	rows, err := r.results(h.DB)
	if err != nil {
		return h.reportFailed(c, err)
	}
	return c.JSON(fiber.Map{"data": rows, "start": r.start, "end": r.end})
}

func (h *Handler) writeResultsCSV(c *fiber.Ctx) error {
	rows, err := h.reportRange(c).results(h.DB)
	if err != nil {
		return err
	}
	w := csv.NewWriter(c)
	w.Write([]string{"Result", "Calls", "Talk time (s)"})
	for _, r := range rows {
		name := r.Result
		if name == "" {
			name = "No result"
		}
		w.Write([]string{csvCell(name), fmt.Sprint(r.Calls), fmt.Sprint(r.Talk)})
	}
	w.Flush()
	return w.Error()
}
