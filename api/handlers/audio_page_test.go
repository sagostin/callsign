package handlers

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/audio"

	"github.com/gofiber/fiber/v2"
)

// audioRoots moves the sound folders into a temporary one. These tests
// convert audio, so they need ffmpeg.
func audioRoots(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath(audio.Command); err != nil {
		t.Skip("ffmpeg isn't installed")
	}
	dir := t.TempDir()
	media, music, prompts, spoken, poll := models.MediaStorageRoot, models.MusicRoot, models.PromptsRoot, spokenDir, spokenPoll
	models.MediaStorageRoot, models.MusicRoot, models.PromptsRoot = dir, filepath.Join(dir, "music"), dir
	spokenDir, spokenPoll = filepath.Join(dir, "spoken"), time.Millisecond
	t.Cleanup(func() {
		models.MediaStorageRoot, models.MusicRoot, models.PromptsRoot, spokenDir, spokenPoll = media, music, prompts, spoken, poll
	})
	return dir
}

// tone is a stereo WAV at a rate no call uses.
func tone(seconds float64) []byte {
	n := int(44100 * seconds)
	var b bytes.Buffer
	b.WriteString("RIFF")
	binary.Write(&b, binary.LittleEndian, uint32(36+n*4))
	b.WriteString("WAVEfmt ")
	binary.Write(&b, binary.LittleEndian, struct {
		Size           uint32
		Format, Ch     uint16
		Rate, Bytes    uint32
		Align, BitsPer uint16
	}{16, 1, 2, 44100, 44100 * 4, 4, 16})
	b.WriteString("data")
	binary.Write(&b, binary.LittleEndian, uint32(n*4))
	for i := 0; i < n; i++ {
		v := int16(8000 * math.Sin(float64(i)*2*math.Pi*440/44100))
		binary.Write(&b, binary.LittleEndian, [2]int16{v, v})
	}
	return b.Bytes()
}

func put(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func upload(t *testing.T, app *fiber.App, method, url, file string, data []byte, fields map[string]string) (int, []byte) {
	t.Helper()
	var b bytes.Buffer
	w := multipart.NewWriter(&b)
	for k, v := range fields {
		w.WriteField(k, v)
	}
	p, _ := w.CreateFormFile("file", file)
	p.Write(data)
	w.Close()
	req := httptest.NewRequest(method, url, &b)
	req.Header.Set("Content-Type", w.FormDataContentType())
	resp, err := app.Test(req, 20000)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, raw
}

// audioApps are the page's routes for tenants 1 and 2 and for the system
// admin.
func audioApps(h *Handler) (one, two, sys *fiber.App) {
	routes := func(app *fiber.App) *fiber.App {
		app.Get("/lib", h.ListMediaFiles)
		app.Post("/lib", h.UploadMediaFile)
		app.Post("/lib/speak", h.SpeakMediaFile)
		app.Put("/lib/:id/file", h.ReplaceMediaFile)
		app.Put("/lib/:id", h.UpdateMediaFile)
		app.Delete("/lib/:id", h.DeleteMediaFile)
		app.Get("/lib/:id/stream", h.StreamMediaFile)
		app.Get("/pl", h.ListPlaylists)
		app.Post("/pl", h.CreatePlaylist)
		app.Put("/pl/default", h.SetDefaultMusic)
		app.Put("/pl/:key", h.RenamePlaylist)
		app.Delete("/pl/:key", h.DeletePlaylist)
		app.Post("/pl/:key/tracks", h.AddTrack)
		app.Delete("/pl/:key/tracks", h.DeleteTrack)
		app.Get("/pl/:key/tracks/stream", h.StreamTrack)
		app.Get("/prompts", h.ListPrompts)
		app.Post("/prompts", h.ReplacePrompt)
		app.Delete("/prompts", h.RestorePrompt)
		app.Get("/prompts/stream", h.StreamPrompt)
		return app
	}
	s := tenantApp(1) // a system admin with a tenant open
	s.Use(SharedAudio)
	return routes(tenantApp(1)), routes(tenantApp(2)), routes(s)
}

func audioHandler(t *testing.T) *Handler {
	db := newTestDB(t, &models.Tenant{}, &models.TenantProfile{}, &models.SettingValue{}, &models.ModuleState{}, &models.MediaFile{},
		&models.GreetingScript{}, &models.SpeechProfile{}, &models.Queue{}, &models.IVRMenu{}, &models.Extension{}, &models.ExtensionProfile{},
		&models.Dialplan{}, &models.DialplanDetail{}, &models.VoicemailBox{})
	db.Create(&models.Tenant{ID: 1, Name: "T", Domain: "t.test", Enabled: true})
	db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test", Enabled: true})
	return &Handler{DB: db}
}

func TestRecordings(t *testing.T) {
	root := audioRoots(t)
	h := audioHandler(t)
	one, two, sys := audioApps(h)

	st, raw := upload(t, one, "POST", "/lib", "opening hours.wav", tone(1), nil)
	var out struct{ Data models.MediaFile }
	json.Unmarshal(raw, &out)
	mine := out.Data
	if st != 201 || mine.Name != "opening hours" || mine.Seconds < 0.95 || mine.Seconds > 1.05 || !strings.HasPrefix(mine.PlaybackPath, root+"/tenants/1/media/recording/") {
		t.Fatalf("upload: %d %s", st, raw)
	}
	b, _ := os.ReadFile(mine.PlaybackPath)
	if len(b) < 44 || binary.LittleEndian.Uint16(b[22:]) != 1 || binary.LittleEndian.Uint32(b[24:]) != 16000 {
		t.Errorf("not a mono 16 kHz WAV: % x", b[:min(44, len(b))])
	}

	// A file that only says it's audio is refused, and leaves nothing.
	for name, data := range map[string][]byte{"fake.wav": []byte("just text"), "list.mp3": []byte("#EXTM3U\n#EXTINF:1,\n/etc/hosts\n"), "short.wav": tone(0.01)} {
		if st, raw := upload(t, one, "POST", "/lib", name, data, nil); st != 400 {
			t.Errorf("%s: %d %s", name, st, raw)
		}
	}
	if left, _ := filepath.Glob(root + "/tenants/1/media/recording/*"); len(left) != 1 {
		t.Errorf("files: %v", left)
	}

	st, raw = upload(t, sys, "POST", "/lib", "x.wav", tone(1), map[string]string{"name": "Provider notice"})
	json.Unmarshal(raw, &out)
	shared := out.Data
	if st != 201 || shared.TenantID != 0 || shared.PlaybackPath != root+"/shared/media/"+shared.Filename {
		t.Fatalf("shared upload: %d %s", st, raw)
	}
	// Every tenant sees and hears it, and none can change it.
	_, raw = doJSON(t, two, "GET", "/lib", "")
	if s := string(raw); !strings.Contains(s, "Provider notice") || !strings.Contains(s, `"shared":true`) || strings.Contains(s, "opening hours") {
		t.Errorf("tenant 2 sees %s", s)
	}
	if _, raw = doJSON(t, sys, "GET", "/lib", ""); strings.Contains(string(raw), "opening hours") || strings.Contains(string(raw), `"shared":true`) {
		t.Errorf("system admin sees %s", raw)
	}
	id := fmt.Sprintf("/lib/%d", shared.ID)
	if st, _ := doJSON(t, two, "GET", id+"/stream", ""); st != 200 {
		t.Errorf("play shared: %d", st)
	}
	for _, m := range []string{"PUT", "DELETE"} {
		if st, _ := doJSON(t, two, m, id, `{"name":"x"}`); st != 404 {
			t.Errorf("tenant %s on shared: %d", m, st)
		}
		if st, _ := doJSON(t, two, m, fmt.Sprintf("/lib/%d", mine.ID), `{"name":"x"}`); st != 404 {
			t.Errorf("tenant 2 %s on tenant 1's: %d", m, st)
		}
	}
	if st, _ := doJSON(t, two, "GET", fmt.Sprintf("/lib/%d/stream", mine.ID), ""); st != 404 {
		t.Errorf("tenant 2 plays tenant 1's: %d", st)
	}

	// Other audio in its place.
	if st, raw := upload(t, one, "PUT", fmt.Sprintf("/lib/%d/file", mine.ID), "new.wav", tone(2), nil); st != 200 || audio.Seconds(mine.PlaybackPath) < 1.9 {
		t.Errorf("replace: %d %s", st, raw)
	}

	// Not while a menu plays it.
	menu := models.IVRMenu{TenantID: 1, Name: "Main", Extension: "500", FlowData: models.IVRFlowData{Nodes: []models.IVRFlowNode{{ID: "a", Type: models.IVRNodePlayAudio, Config: map[string]interface{}{"audioFile": mine.PlaybackPath}}}}}
	if err := h.DB.Create(&menu).Error; err != nil {
		t.Fatal(err)
	}
	if st, raw := doJSON(t, one, "DELETE", fmt.Sprintf("/lib/%d", mine.ID), ""); st != 409 || !strings.Contains(string(raw), "Main") {
		t.Errorf("delete a played recording: %d %s", st, raw)
	}
	h.DB.Delete(&menu)
	if st, _ := doJSON(t, one, "DELETE", fmt.Sprintf("/lib/%d", mine.ID), ""); st != 200 {
		t.Errorf("delete: %d", st)
	}
	if _, err := os.Stat(mine.PlaybackPath); err == nil {
		t.Error("the file is still there")
	}
}

func TestPlaylists(t *testing.T) {
	root := audioRoots(t)
	h := audioHandler(t)
	one, two, sys := audioApps(h)
	put(t, root+"/music/8000/stock.wav", tone(1))
	put(t, root+"/music/16000/stock.wav", tone(1))

	if st, raw := doJSON(t, one, "POST", "/pl", `{"name":"Smooth jazz"}`); st != 201 || !strings.Contains(string(raw), `"key":"smooth_jazz"`) {
		t.Fatalf("create: %d %s", st, raw)
	}
	if st, _ := doJSON(t, one, "POST", "/pl", `{"name":"smooth JAZZ"}`); st != 400 {
		t.Error("the same name twice")
	}
	if st, raw := doJSON(t, one, "POST", "/pl", `{"name":"../../x"}`); st != 201 || !strings.Contains(string(raw), `"key":"x"`) {
		t.Errorf("a path as a name: %d %s", st, raw)
	}
	for i := 0; i < 2; i++ {
		if st, raw := upload(t, one, "POST", "/pl/smooth_jazz/tracks", "Blue Train.wav", tone(1), nil); st != 201 {
			t.Fatalf("add: %d %s", st, raw)
		}
	}
	for _, f := range []string{"8000/smooth_jazz/Blue Train.wav", "16000/smooth_jazz/Blue Train.wav", "16000/smooth_jazz/Blue Train 2.wav"} {
		if audio.Seconds(root+"/music/tenants/1/"+f) < 0.9 {
			t.Errorf("%s isn't there", f)
		}
	}
	const jazz = "local_stream://tenant_1_smooth_jazz"
	if got := models.HoldMusic(h.DB, 1, nil); got != jazz {
		t.Errorf("a tenant's only music isn't what callers hear: %q", got)
	}
	if st, _ := doJSON(t, one, "GET", "/pl/smooth_jazz/tracks/stream?name=Blue%20Train", ""); st != 200 {
		t.Errorf("play: %d", st)
	}
	if st, _ := doJSON(t, one, "GET", "/pl/_main/tracks/stream?name=stock&shared=1", ""); st != 200 {
		t.Errorf("play shared: %d", st)
	}
	if st, _ := doJSON(t, two, "GET", "/pl/smooth_jazz/tracks/stream?name=Blue%20Train", ""); st != 404 {
		t.Errorf("tenant 2 plays tenant 1's: %d", st)
	}
	if _, raw := doJSON(t, two, "GET", "/pl", ""); strings.Contains(string(raw), "jazz") || !strings.Contains(string(raw), "Server music") {
		t.Errorf("tenant 2 sees %s", raw)
	}

	// The system admin's playlist is shared, and can be everyone's default.
	doJSON(t, sys, "POST", "/pl", `{"name":"Calm"}`)
	if st, raw := upload(t, sys, "POST", "/pl/calm/tracks", "a.wav", tone(1), nil); st != 201 {
		t.Fatalf("shared track: %d %s", st, raw)
	}
	if st, raw := doJSON(t, sys, "PUT", "/pl/default", `{"value":"local_stream://default_calm"}`); st != 200 {
		t.Fatalf("shared default: %d %s", st, raw)
	}
	if got := models.HoldMusic(h.DB, 2, nil); got != "local_stream://default_calm" {
		t.Errorf("tenant 2 hears %q", got)
	}
	if st, _ := doJSON(t, two, "PUT", "/pl/default", `{"value":"`+jazz+`"}`); st != 400 {
		t.Error("tenant 2 picked tenant 1's music")
	}
	if st, _ := doJSON(t, one, "PUT", "/pl/default", `{"value":"`+jazz+`"}`); st != 200 || models.HoldMusic(h.DB, 1, nil) != jazz {
		t.Error("tenant 1 couldn't pick its own music")
	}
	if st, _ := doJSON(t, two, "DELETE", "/pl/calm", ""); st != 404 {
		t.Error("a tenant deleted shared music")
	}

	// A new name keeps the stream, so nothing has to be changed.
	doJSON(t, one, "PUT", "/pl/smooth_jazz", `{"name":"Evening"}`)
	if s := models.TenantMusicStreams(1); len(s) != 1 || s[0].Value != jazz || s[0].Label != "Your music: Evening" {
		t.Errorf("renamed: %+v", s)
	}

	// Not while a queue plays it.
	q := models.Queue{TenantID: 1, Name: "Sales", MohSound: jazz}
	h.DB.Create(&q)
	if st, raw := doJSON(t, one, "DELETE", "/pl/smooth_jazz", ""); st != 409 || !strings.Contains(string(raw), "Sales") {
		t.Errorf("delete played: %d %s", st, raw)
	}
	h.DB.Delete(&q)
	doJSON(t, one, "DELETE", "/pl/smooth_jazz/tracks?name=Blue%20Train%202", "")
	doJSON(t, one, "DELETE", "/pl/smooth_jazz/tracks?name=Blue%20Train", "")
	if p := models.FindPlaylist(1, "smooth_jazz"); p == nil || len(p.Tracks) != 0 || p.Name != "Evening" {
		t.Errorf("emptied: %+v", p)
	}
	if st, _ := doJSON(t, one, "DELETE", "/pl/smooth_jazz", ""); st != 200 || models.FindPlaylist(1, "smooth_jazz") != nil {
		t.Error("not deleted")
	}
	// Its default went with it: the provider's plays again.
	if got := models.HoldMusic(h.DB, 1, nil); got != "local_stream://default_calm" {
		t.Errorf("after deleting its music tenant 1 hears %q", got)
	}
	if st, _ := doJSON(t, sys, "DELETE", "/pl/_main", ""); st != 400 {
		t.Error("the server's own music was deleted")
	}
	if st, _ := doJSON(t, sys, "DELETE", "/pl/_main/tracks?name=stock", ""); st != 400 {
		t.Error("the server's last track was deleted")
	}
}

// A tenant's first music starts its streams, and its last stops them.
func TestMusicReachesTheSwitch(t *testing.T) {
	audioRoots(t)
	h := audioHandler(t)
	one, _, _ := audioApps(h)
	conn, api := fsConnected, fsAPIFunc
	ran := make(chan string, 200)
	fsConnected = func(*Handler) bool { return true }
	fsAPIFunc = func(_ *Handler, cmd string) (string, error) { ran <- cmd; return "+OK", nil }
	t.Cleanup(func() { fsConnected, fsAPIFunc = conn, api })
	wait := func(want ...string) {
		t.Helper()
		end := time.After(3 * time.Second)
		for len(want) > 0 {
			select {
			case c := <-ran:
				want = slices.DeleteFunc(want, func(w string) bool { return w == c })
			case <-end:
				t.Fatalf("not run: %v", want)
			}
		}
	}
	doJSON(t, one, "POST", "/pl", `{"name":"Jazz"}`)
	upload(t, one, "POST", "/pl/jazz/tracks", "a.wav", tone(1), nil)
	wait("local_stream start tenant_1_jazz", "local_stream start tenant_1_jazz/8000", "local_stream start tenant_1_jazz/16000", "local_stream reload tenant_1_jazz/16000")
	doJSON(t, one, "DELETE", "/pl/jazz/tracks?name=a", "")
	wait("local_stream stop tenant_1_jazz", "local_stream stop tenant_1_jazz/8000", "local_stream stop tenant_1_jazz/16000")
}

// Music uploaded for one rate only is given the other.
func TestCompleteMusic(t *testing.T) {
	root := audioRoots(t)
	h := audioHandler(t)
	put(t, root+"/music/tenants/1/8000/Holiday/bells.wav", tone(1))
	put(t, root+"/music/tenants/1/16000/Holiday/snow.wav", tone(1))
	h.CompleteMusic()
	for _, f := range []string{"16000/Holiday/bells.wav", "8000/Holiday/snow.wav"} {
		if audio.Seconds(root+"/music/tenants/1/"+f) < 0.9 {
			t.Errorf("%s wasn't made", f)
		}
	}
	if p := models.Playlists(1); len(p) != 1 || len(p[0].Tracks) != 2 || p[0].Name != "Holiday" {
		t.Errorf("playlists: %+v", p)
	}
}

func TestReplacePrompts(t *testing.T) {
	root := audioRoots(t)
	h := audioHandler(t)
	one, two, sys := audioApps(h)
	stock := tone(1)
	for _, f := range []string{"ivr/8000/ivr-welcome.wav", "ivr/16000/ivr-welcome.wav", "digits/8000/1.wav", "voicemail/8000/vm-hello.wav"} {
		put(t, root+"/en/us/callie/"+f, stock)
	}
	length := func(tenant uint) float64 {
		t.Helper()
		f, err := models.PromptAudio(tenant, "en/us/callie", "ivr/ivr-welcome.wav")
		if err != nil {
			t.Fatal(err)
		}
		return math.Round(audio.Seconds(f))
	}
	replaced := func(app *fiber.App) string {
		_, raw := doJSON(t, app, "GET", "/prompts", "")
		var out struct{ Data []models.Prompt }
		json.Unmarshal(raw, &out)
		for _, p := range out.Data {
			if p.Path == "ivr/ivr-welcome.wav" {
				if p.Name != "Welcome" || p.Group != "Menus and calls" {
					t.Errorf("prompt: %+v", p)
				}
				return p.Replaced
			}
		}
		t.Fatalf("not listed: %s", raw)
		return ""
	}
	which := map[string]string{"path": "ivr/ivr-welcome.wav"}

	if st, raw := upload(t, one, "POST", "/prompts", "a.wav", tone(2), which); st != 201 {
		t.Fatalf("tenant replaces: %d %s", st, raw)
	}
	if length(1) != 2 || length(2) != 1 || length(0) != 1 || replaced(one) != "tenant" || replaced(two) != "" {
		t.Error("a tenant's prompt isn't just its own")
	}
	if f := models.PromptFile(1, "", "ivr/ivr-welcome.wav"); f != root+"/tenants/1/en/us/callie/ivr/ivr-welcome.wav" {
		t.Errorf("calls play %q", f)
	}

	// The system admin, twice: the original is still the pack's.
	for _, n := range []float64{4, 3} {
		if st, raw := upload(t, sys, "POST", "/prompts", "b.wav", tone(n), which); st != 201 {
			t.Fatalf("system replaces: %d %s", st, raw)
		}
	}
	if length(1) != 2 || length(2) != 3 || replaced(two) != "system" || replaced(sys) != "system" {
		t.Error("the system admin's prompt isn't everyone's")
	}
	// A pack installed again gets it back at the next start.
	put(t, root+"/en/us/callie/ivr/8000/ivr-welcome.wav", stock)
	put(t, root+"/en/us/callie/ivr/16000/ivr-welcome.wav", stock)
	if err := models.ApplyReplacedPrompts(); err != nil || length(2) != 3 {
		t.Errorf("applied: %v, %.0f s", err, length(2))
	}

	doJSON(t, one, "DELETE", "/prompts?path=ivr/ivr-welcome.wav", "")
	if length(1) != 3 || replaced(one) != "system" {
		t.Error("the tenant didn't go back to the provider's")
	}
	if st, _ := doJSON(t, sys, "DELETE", "/prompts?path=ivr/ivr-welcome.wav", ""); st != 200 {
		t.Error("restore")
	}
	got, _ := os.ReadFile(root + "/en/us/callie/ivr/8000/ivr-welcome.wav")
	if !bytes.Equal(got, stock) || replaced(sys) != "" {
		t.Error("the original isn't back")
	}

	for _, p := range []string{"ivr/none.wav", "../../etc/passwd", "ivr/../../x.wav", ""} {
		if st, _ := upload(t, one, "POST", "/prompts", "a.wav", tone(1), map[string]string{"path": p}); st != 404 {
			t.Errorf("replaced %q: %d", p, st)
		}
	}
	if st, _ := upload(t, one, "POST", "/prompts", "a.wav", tone(1), map[string]string{"path": "ivr/ivr-welcome.wav", "pack": "../x/y"}); st != 404 {
		t.Error("a pack outside the folder")
	}
}

// The built-in voice is the switch's: it's given the words in a variable,
// so they can't be read as commands.
func TestBuiltInVoice(t *testing.T) {
	audioRoots(t)
	h := audioHandler(t)
	conn, api := fsConnected, fsAPIFunc
	t.Cleanup(func() { fsConnected, fsAPIFunc = conn, api })
	one, _, _ := audioApps(h)

	var said, file string
	polls := 0
	fsConnected = func(*Handler) bool { return true }
	fsAPIFunc = func(_ *Handler, cmd string) (string, error) {
		if _, text, ok := strings.Cut(cmd, " spoken_text "); ok {
			said = text
		}
		if _, rest, ok := strings.Cut(cmd, "record_session:"); ok {
			file, _, _ = strings.Cut(rest, "^")
			os.WriteFile(file, tone(1), 0o644)
		}
		if strings.HasPrefix(cmd, "uuid_exists") {
			polls++
			return map[bool]string{true: "true", false: "false"}[polls < 3], nil
		}
		return "+OK", nil
	}
	src, err := h.switchSpeak(t.Context(), "We’re open\n\nCall ${uuid} back|'now'^hangup\r\n", "default")
	if err != nil || src != file {
		t.Fatalf("spoke to %q: %v", src, err)
	}
	if said != "We're open. Call uuid back 'now' hangup." {
		t.Errorf("said %q", said)
	}

	long := strings.Repeat("a", maxSwitchChars+1)
	if st, _ := doJSON(t, one, "POST", "/lib/speak", `{"name":"Long","text":"`+long+`"}`); st != 400 {
		t.Errorf("too long: %d", st)
	}
	fsConnected = func(*Handler) bool { return false }
	if _, err := h.switchSpeak(t.Context(), "Hi", ""); err == nil {
		t.Error("spoke without the switch")
	}
}

// Greetings from the old page become recordings; people's own don't.
func TestMoveGreetings(t *testing.T) {
	root := audioRoots(t)
	h := audioHandler(t)
	one, user := uint(1), uint(4)
	put(t, root+"/tenants/1/greetings/a.wav", tone(1))
	h.DB.Create(&models.GreetingScript{TenantID: &one, Name: "Hours", ScriptText: "We are open", FilePath: root + "/tenants/1/greetings/a.wav", Status: "ready", VoiceID: "slt"})
	h.DB.Create(&models.GreetingScript{TenantID: &one, Name: "Draft", ScriptText: "Later"})
	h.DB.Create(&models.GreetingScript{TenantID: &one, UserID: &user, Name: "Mine", ScriptText: "Hi"})
	for i := 0; i < 2; i++ {
		if err := models.MoveGreetingsToRecordings(h.DB); err != nil {
			t.Fatal(err)
		}
	}
	var got []models.MediaFile
	h.DB.Order("name").Find(&got)
	if len(got) != 2 || got[0].Status != models.MediaFailed || got[0].Text != "Later" || got[1].PlaybackPath != root+"/tenants/1/greetings/a.wav" || got[1].Seconds < 0.9 {
		t.Errorf("recordings: %+v", got)
	}
	var left int64
	h.DB.Model(&models.GreetingScript{}).Count(&left)
	if left != 1 {
		t.Errorf("%d greetings left", left)
	}
}

// Everything that plays a sound takes a shared recording, and refuses
// another tenant's.
func TestSharedRecordingIsPlayable(t *testing.T) {
	db := audioHandler(t).DB
	shared, theirs := models.SoundsRoot+"/shared/media/hours.wav", models.SoundsRoot+"/tenants/2/media/recording/hours.wav"
	if err := models.ValidateIVRAudio(db, 1, shared); err != nil {
		t.Errorf("menu: %v", err)
	}
	if err := models.CheckTenantSound(1, "t.test", shared); err != nil {
		t.Errorf("dial plan: %v", err)
	}
	if models.ValidateIVRAudio(db, 1, theirs) == nil || models.CheckTenantSound(1, "t.test", theirs) == nil {
		t.Error("another tenant's recording was taken")
	}
}
