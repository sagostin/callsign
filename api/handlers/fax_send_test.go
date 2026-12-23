package handlers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
)

func TestParseRecipients(t *testing.T) {
	got, err := parseRecipients([]string{"(555) 123-4567, +1 555 765 4321\n5551234567"})
	if err != nil || len(got) != 2 || got[0] != "5551234567" || got[1] != "+15557654321" {
		t.Fatalf("%v %v", got, err)
	}
	for _, bad := range []string{"", "call me", "12"} {
		if _, err := parseRecipients([]string{bad}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// Sending a prepared fax queues a job per number with its own copy; a
// plain user can only send from their own box and only their prepared
// document; cancel, retry and forward move jobs through their states.
func TestFaxSendFlow(t *testing.T) {
	root := t.TempDir()
	old := esl.FaxRoot
	esl.FaxRoot = root
	defer func() { esl.FaxRoot = old }()

	db := newTestDB(t, &models.Tenant{}, &models.Extension{}, &models.User{}, &models.FaxBox{}, &models.FaxJob{}, &models.FaxAttempt{}, &models.FaxPrepared{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test"})
	db.Create(&models.Extension{ID: 7, TenantID: 1, Extension: "1001"})
	mine := models.FaxBox{TenantID: 1, Name: "Mine", DID: "5550001", Extension: "1001", Enabled: true, UUID: uuid.New()}
	other := models.FaxBox{TenantID: 1, Name: "Other", DID: "5550002", Extension: "1002", Enabled: true, UUID: uuid.New()}
	db.Create(&mine)
	db.Create(&other)

	prep := func(user uint) models.FaxPrepared {
		id := uuid.New()
		dir := filepath.Join(root, "1", "prepared", id.String())
		os.MkdirAll(dir, 0755)
		os.WriteFile(filepath.Join(dir, "fax.tif"), []byte("II*\x00tiff"), 0644)
		os.WriteFile(filepath.Join(dir, "doc.pdf"), []byte("%PDF-1.4"), 0644)
		p := models.FaxPrepared{UUID: id, TenantID: 1, UserID: user, Dir: dir, Pages: 2, ExpiresAt: time.Now().Add(time.Hour)}
		db.Create(&p)
		return p
	}

	fh := &FaxHandler{Handler: &Handler{DB: db}}
	app := func(role models.UserRole, user uint) *fiber.App {
		a := fiber.New()
		ext := uint(7)
		a.Use(func(c *fiber.Ctx) error {
			c.Locals("claims", &middleware.Claims{UserID: user, ExtensionID: &ext})
			c.Locals("user_id", user)
			c.Locals("role", role)
			c.Locals("tenant_id", uint(1))
			return c.Next()
		})
		a.Post("/send", fh.SendFax)
		a.Post("/jobs/:jobId/cancel", fh.CancelFax)
		a.Post("/jobs/:jobId/retry", fh.RetryFax)
		a.Post("/jobs/:jobId/forward", fh.ForwardFax)
		return a
	}
	user := app(models.RoleUser, 5)

	p := prep(5)
	body := func(box uint, prepared uuid.UUID, to string) string {
		b, _ := json.Marshal(map[string]interface{}{"prepared_id": prepared.String(), "fax_box_id": box, "to": to})
		return string(b)
	}
	if st, _ := doJSON(t, user, "POST", "/send", body(other.ID, p.UUID, "5551234567")); st != 404 {
		t.Fatalf("sent from another user's box: %d", st)
	}
	if st, _ := doJSON(t, app(models.RoleUser, 6), "POST", "/send", body(mine.ID, p.UUID, "5551234567")); st != 404 {
		t.Fatalf("sent someone else's prepared fax: %d", st)
	}
	st, raw := doJSON(t, user, "POST", "/send", body(mine.ID, p.UUID, "5551234567, 5559876543"))
	if st != 202 {
		t.Fatalf("send: %d %s", st, raw)
	}
	var jobs []models.FaxJob
	db.Order("id").Find(&jobs)
	if len(jobs) != 2 || jobs[0].Status != models.FaxStatusQueued || jobs[0].Pages != 2 || jobs[0].SentBy == nil || *jobs[0].SentBy != 5 {
		t.Fatalf("jobs: %+v", jobs)
	}
	for _, j := range jobs {
		if _, err := os.Stat(j.FileName); err != nil {
			t.Fatalf("job file: %v", err)
		}
	}
	if _, err := os.Stat(p.Dir); !os.IsNotExist(err) {
		t.Fatal("prepared copy kept after sending")
	}

	id := strconv.Itoa(int(jobs[0].ID))
	if st, _ := doJSON(t, user, "POST", "/jobs/"+id+"/retry", ""); st != 409 {
		t.Fatalf("retry of a queued fax: %d", st)
	}
	if st, _ := doJSON(t, user, "POST", "/jobs/"+id+"/cancel", ""); st != 200 {
		t.Fatalf("cancel: %d", st)
	}
	if st, _ := doJSON(t, user, "POST", "/jobs/"+id+"/cancel", ""); st != 409 {
		t.Fatalf("second cancel: %d", st)
	}
	if st, _ := doJSON(t, user, "POST", "/jobs/"+id+"/retry", ""); st != 200 {
		t.Fatalf("retry: %d", st)
	}
	var j models.FaxJob
	db.First(&j, jobs[0].ID)
	if j.Status != models.FaxStatusQueued || j.Attempts != 0 {
		t.Fatalf("after retry: %+v", j)
	}

	st, raw = doJSON(t, user, "POST", "/jobs/"+id+"/forward", `{"fax_box_id":`+strconv.Itoa(int(mine.ID))+`,"to":"5550009999"}`)
	if st != 202 {
		t.Fatalf("forward: %d %s", st, raw)
	}
	var n int64
	db.Model(&models.FaxJob{}).Where("callee_number = ? AND source_type = ?", "5550009999", "forward").Count(&n)
	if n != 1 {
		t.Fatal("forward job missing")
	}
}
