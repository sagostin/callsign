package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"slices"
	"sort"
	"testing"

	"callsign/middleware"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func TestFileUnder(t *testing.T) {
	root := "/var/lib/freeswitch/recordings"
	cases := []struct {
		path string
		want string
		ok   bool
	}{
		{"/var/lib/freeswitch/recordings/pbx.test/2026/12/22/abc.wav", "/var/lib/freeswitch/recordings/pbx.test/2026/12/22/abc.wav", true},
		{"/var/lib/freeswitch/recordings/pbx.test/../other.test/x.wav", "/var/lib/freeswitch/recordings/other.test/x.wav", true},
		{"/var/lib/freeswitch/recordings/../db/core.db", "", false},
		{"/var/lib/freeswitch/recordings-evil/x.wav", "", false},
		{"/var/lib/freeswitch/recordings", "", false},
		{"/var/lib/freeswitch/recordings/", "", false},
		{"/etc/passwd", "", false},
		{"recordings/x.wav", "", false},
		{"", "", false},
	}
	for _, tc := range cases {
		got, ok := fileUnder(root, tc.path)
		if ok != tc.ok || got != tc.want {
			t.Errorf("fileUnder(%q) = %q, %v; want %q, %v", tc.path, got, ok, tc.want, tc.ok)
		}
	}
}

func TestContentDispositionIsSafe(t *testing.T) {
	cases := map[string]string{
		"865b9dea.wav":              `attachment; filename="865b9dea.wav"`,
		"my greeting.wav":           `attachment; filename="my_greeting.wav"`,
		"a\"b\r\nX-Injected: 1.wav": `attachment; filename="a_b__X-Injected__1.wav"`,
		"../../etc/passwd":          `attachment; filename="passwd"`,
		`..\..\boot.ini`:            `attachment; filename="boot.ini"`,
		"":                          `attachment; filename="recording.wav"`,
		"..":                        `attachment; filename="recording.wav"`,
		"\u00e9t\u00e9.wav":         `attachment; filename="_t_.wav"`,
	}
	for in, want := range cases {
		if got := contentDisposition("attachment", in); got != want {
			t.Errorf("contentDisposition(%q) = %s; want %s", in, got, want)
		}
	}
}

func TestTenantMediaPath(t *testing.T) {
	cases := []struct {
		tenant uint
		rel    string
		ok     bool
	}{
		{1, "tenants/1/media/greeting/hello.wav", true},
		{1, "tenants/2/media/greeting/hello.wav", false},
		{1, "tenants/1/media/../../2/media/x.wav", false},
		{1, "tenants/1/media/../../../en/us/callie/x.wav", false},
		{1, "/usr/share/freeswitch/sounds/tenants/1/media/x.wav", false},
		{1, "tenants/1/media", false},
		{1, "", false},
	}
	for _, tc := range cases {
		got, ok := tenantMediaPath(tc.tenant, tc.rel)
		if ok != tc.ok {
			t.Errorf("tenantMediaPath(%d, %q) = %q, %v; want ok=%v", tc.tenant, tc.rel, got, ok, tc.ok)
		}
		if ok && got != "/usr/share/freeswitch/sounds/"+tc.rel {
			t.Errorf("tenantMediaPath(%d, %q) = %q", tc.tenant, tc.rel, got)
		}
	}
}

func TestValidMediaType(t *testing.T) {
	for _, ok := range []string{"greeting", "recording", "music", "queue", "custom"} {
		if !validMediaType(ok) {
			t.Errorf("validMediaType(%q) = false", ok)
		}
	}
	for _, bad := range []string{"", "system", "../../../../etc", "greeting/../..", "Music"} {
		if validMediaType(bad) {
			t.Errorf("validMediaType(%q) = true", bad)
		}
	}
}

func TestTenantMusicFileRejectsOtherTenants(t *testing.T) {
	for _, p := range []string{"", "tenants", "tenants/2/8000/song.wav", "../../../etc/passwd", "/tenants/2/8000/x.wav", "8000/../tenants/2/x.wav"} {
		if got, ok := tenantMusicFile(1, p); ok {
			t.Errorf("tenantMusicFile(1, %q) = %q; want rejected", p, got)
		}
	}
}

func TestAudioContentType(t *testing.T) {
	cases := map[string]string{"a.wav": "audio/wav", "a.WAV": "audio/wav", "a.mp3": "audio/mpeg", "a.ogg": "audio/ogg", "a.exe": "application/octet-stream"}
	for in, want := range cases {
		if got := audioContentType(in); got != want {
			t.Errorf("audioContentType(%q) = %q; want %q", in, got, want)
		}
	}
}

// A portal user sees, streams and deletes only their own extension's call
// recordings; a spoofed outside caller ID doesn't make a call theirs. An
// admin sees the tenant's. A row whose file lies outside the recordings
// root is never served.
func TestCallRecordingsScopedForPortalUser(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Extension{}, &models.CallRecording{}, &models.Transcription{}, &models.TranscriptionSegment{}, &models.TranscriptSummary{}, &models.SummaryTemplate{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Extension{TenantID: 7, Extension: "1001"}) // id 1
	db.Create(&models.Extension{TenantID: 7, Extension: "1002"}) // id 2
	one := uint(1)
	rec := func(caller, callee, dir string, ext *uint, tenant uint, path string) {
		if path == "" {
			path = models.CallRecordingsRoot + "/pbx.test/x.wav"
		}
		if err := db.Create(&models.CallRecording{TenantID: tenant, CallerNumber: caller, CalleeNumber: callee,
			Direction: dir, ExtensionID: ext, FilePath: path, CallUUID: caller + callee + dir}).Error; err != nil {
			t.Fatal(err)
		}
	}
	rec("5551234", "1001", "inbound", &one, 7, "")      // 1: own, by extension id
	rec("1005", "1001", "local", nil, 7, "")            // 2: own, as callee
	rec("1001", "5559999", "outbound", nil, 7, "")      // 3: own, as caller
	rec("1001", "1002", "inbound", nil, 7, "")          // 4: spoofed caller ID from outside
	rec("1002", "1003", "local", nil, 7, "")            // 5: someone else's
	rec("1005", "1001", "local", nil, 8, "")            // 6: other tenant
	rec("1001", "1005", "local", nil, 7, "/etc/passwd") // 7: own, but file outside root

	h := &Handler{DB: db}
	newApp := func(role models.UserRole, extID *uint) *fiber.App {
		app := fiber.New()
		app.Use(func(c *fiber.Ctx) error {
			tenant := uint(7)
			c.Locals("claims", &middleware.Claims{Role: role, TenantID: &tenant, ExtensionID: extID})
			c.Locals("role", role)
			c.Locals("tenant_id", tenant)
			return c.Next()
		})
		app.Get("/recordings", h.ListRecordings)
		app.Get("/recordings/:id/stream", h.StreamRecording)
		app.Delete("/recordings/:id", h.DeleteRecording)
		return app
	}
	list := func(app *fiber.App) []int {
		resp, err := app.Test(httptest.NewRequest("GET", "/recordings?kind=call", nil))
		if err != nil {
			t.Fatal(err)
		}
		var out struct {
			Data []models.CallRecording `json:"data"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		var ids []int
		for _, r := range out.Data {
			ids = append(ids, int(r.ID))
		}
		sort.Ints(ids)
		return ids
	}
	status := func(app *fiber.App, method, url string) int {
		resp, err := app.Test(httptest.NewRequest(method, url, nil))
		if err != nil {
			t.Fatal(err)
		}
		return resp.StatusCode
	}

	user := newApp(models.RoleUser, &one)
	if got := list(user); !slices.Equal(got, []int{1, 2, 3, 7}) {
		t.Errorf("portal user sees %v; want [1 2 3 7]", got)
	}
	if got := list(newApp(models.RoleTenantAdmin, nil)); !slices.Equal(got, []int{1, 2, 3, 4, 5, 7}) {
		t.Errorf("admin sees %v; want [1 2 3 4 5 7]", got)
	}
	if got := list(newApp(models.RoleUser, nil)); len(got) != 0 {
		t.Errorf("user with no extension sees %v; want none", got)
	}
	// Another extension's recording can't be streamed or deleted by id.
	if s := status(user, "GET", "/recordings/5/stream?kind=call"); s != 404 {
		t.Errorf("stream someone else's: %d; want 404", s)
	}
	if s := status(user, "GET", "/recordings/5/stream"); s != 404 {
		t.Errorf("stream someone else's without kind: %d; want 404", s)
	}
	if s := status(user, "DELETE", "/recordings/5?kind=call"); s != 404 {
		t.Errorf("delete someone else's: %d; want 404", s)
	}
	// A plain user can't delete from the tenant's library.
	if s := status(user, "DELETE", "/recordings/5"); s != 403 {
		t.Errorf("library delete as user: %d; want 403", s)
	}
	// The file path is checked, not trusted.
	if s := status(newApp(models.RoleTenantAdmin, nil), "GET", "/recordings/7/stream?kind=call"); s != 404 {
		t.Errorf("stream of a path outside the root: %d; want 404", s)
	}
	var n int64
	db.Model(&models.CallRecording{}).Where("id = 5").Count(&n)
	if n != 1 {
		t.Error("recording 5 was deleted by another extension's user")
	}
	if s := status(user, "DELETE", "/recordings/2?kind=call"); s != 200 {
		t.Errorf("delete own: %d; want 200", s)
	}
}
