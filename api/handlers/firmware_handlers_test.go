package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"callsign/config"
	"callsign/models"
)

type fwReply struct {
	Error string `json:"error"`
	Data  struct {
		ID       uint           `json:"id"`
		UUID     string         `json:"uuid"`
		Ready    bool           `json:"ready"`
		Received int64          `json:"received"`
		Checksum string         `json:"checksum"`
		InUse    bool           `json:"in_use"`
		Counts   map[string]int `json:"counts"`
	} `json:"data"`
	Phones []firmwarePhone `json:"phones"`
}

func fwFixture(t *testing.T) (*devSecFixture, func(method, path string, body interface{}) (int, fwReply), func(path string) (int, string)) {
	t.Helper()
	f := newDevSecFixture(t)
	f.h.Config = &config.Config{FirmwarePath: t.TempDir(), PublicURL: "https://pbx.test"}
	f.app.Get("/api/firmware/:uuid/*", f.h.DownloadFirmware)
	g := f.app.Group("/fw")
	g.Get("/", f.h.ListFirmware)
	g.Post("/", f.h.CreateFirmware)
	g.Get("/:id", f.h.GetFirmware)
	g.Put("/:id", f.h.UpdateFirmware)
	g.Delete("/:id", f.h.DeleteFirmware)
	g.Put("/:id/upload", f.h.UploadFirmware)
	g.Post("/:id/set-default", f.h.SetDefaultFirmware)
	g.Post("/:id/tell", f.h.TellFirmwarePhones)
	g.Post("/:id/phones/:device", f.h.TryFirmware)
	g.Delete("/:id/phones/:device", f.h.UntryFirmware)
	call := func(method, path string, body interface{}) (int, fwReply) {
		t.Helper()
		raw, isRaw := body.([]byte)
		if !isRaw && body != nil {
			raw, _ = json.Marshal(body)
		}
		req := httptest.NewRequest(method, path, bytes.NewReader(raw))
		if !isRaw {
			req.Header.Set("Content-Type", "application/json")
		}
		resp, err := f.app.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		var out fwReply
		b, _ := io.ReadAll(resp.Body)
		_ = json.Unmarshal(b, &out)
		return resp.StatusCode, out
	}
	get := func(path string) (int, string) {
		t.Helper()
		resp, err := f.app.Test(httptest.NewRequest("GET", path, nil), -1)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	return f, call, get
}

func addFirmware(t *testing.T, call func(string, string, interface{}) (int, fwReply), version string, content []byte) fwReply {
	t.Helper()
	code, r := call("POST", "/fw/", map[string]interface{}{"manufacturer": "Yealink", "models": []string{"T54W", "T57W"},
		"version": version, "file_name": "T54W-" + version + ".rom", "file_size": len(content)})
	if code != 201 {
		t.Fatalf("create: %d %s", code, r.Error)
	}
	for off := 0; off < len(content); off += 8 {
		end := min(off+8, len(content))
		if code, up := call("PUT", fmt.Sprintf("/fw/%d/upload?offset=%d", r.Data.ID, off), content[off:end]); code != 200 {
			t.Fatalf("upload at %d: %d %s", off, code, up.Error)
		}
	}
	return r
}

func TestFirmwareUpload(t *testing.T) {
	f, call, get := fwFixture(t)
	content := []byte("a firmware file, in pieces")

	for name, in := range map[string]map[string]interface{}{
		"zip":       {"manufacturer": "Yealink", "models": []string{"T54W"}, "version": "1", "file_name": "x.zip", "file_size": 9},
		"make":      {"manufacturer": "Poly", "models": []string{"VVX450"}, "version": "1", "file_name": "x.ld", "file_size": 9},
		"no models": {"manufacturer": "Yealink", "version": "1", "file_name": "x.rom", "file_size": 9},
		"no size":   {"manufacturer": "Yealink", "models": []string{"T54W"}, "version": "1", "file_name": "x.rom"},
		"spaces":    {"manufacturer": "Yealink", "models": []string{"T54W"}, "version": "1 beta", "file_name": "x.rom", "file_size": 9},
	} {
		if code, r := call("POST", "/fw/", in); code != 400 || r.Error == "" {
			t.Errorf("%s: %d %q", name, code, r.Error)
		}
	}

	code, r := call("POST", "/fw/", map[string]interface{}{"manufacturer": "Yealink", "models": []string{"T54W"}, "version": "96.86.0.70",
		"file_name": "../../etc/T54W 96.rom", "file_size": len(content)})
	if code != 201 || r.Data.Ready {
		t.Fatalf("create: %d %+v", code, r)
	}
	path := fmt.Sprintf("/fw/%d/upload?offset=", r.Data.ID)
	if code, _ := call("PUT", path+"5", content[5:]); code != 409 {
		t.Errorf("a piece out of order: %d", code)
	}
	if code, _ := call("PUT", path+"0", append(content, 'x')); code != 409 {
		t.Errorf("a piece past the end: %d", code)
	}
	if code, _ := call("PUT", path+"0", content[:10]); code != 200 {
		t.Fatal("first piece refused")
	}
	url := "/api/firmware/" + r.Data.UUID + "/"
	if code, _ := get(url + "T54W_96.rom"); code != 404 {
		t.Errorf("half a file was served: %d", code)
	}
	if code, _ := call("POST", fmt.Sprintf("/fw/%d/set-default", r.Data.ID), nil); code != 409 {
		t.Errorf("half a file was put in use: %d", code)
	}
	sum := sha256.Sum256(content)
	if code, up := call("PUT", path+"10", content[10:]); code != 200 || !up.Data.Ready || up.Data.Checksum != hex.EncodeToString(sum[:]) {
		t.Fatalf("last piece: %d %+v", code, up)
	}
	if code, _ := call("PUT", path+"0", content); code != 409 {
		t.Errorf("a finished file was overwritten: %d", code)
	}

	for p, want := range map[string]int{url + "T54W_96.rom": 200, url + "gxp21xx/1.0/T54W_96.rom": 200, url + "other.rom": 404,
		url: 404, url + "%2e%2e/T54W_96.rom.part": 404, "/api/firmware/nonsense/T54W_96.rom": 404,
		"/api/firmware/00000000-0000-0000-0000-000000000000/T54W_96.rom": 404} {
		code, body := get(p)
		if code != want || want == 200 && body != string(content) {
			t.Errorf("GET %s: %d", p, code)
		}
	}

	var row models.Firmware
	f.db.First(&row, r.Data.ID)
	file := f.h.firmwareFile(&row)
	if _, err := os.Stat(file); err != nil {
		t.Fatal(err)
	}
	if code, _ := call("DELETE", fmt.Sprintf("/fw/%d", r.Data.ID), nil); code != 200 {
		t.Error("delete refused")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Error("the file outlived its row")
	}
}

func TestFirmwareReachesPhones(t *testing.T) {
	f, call, get := fwFixture(t)
	f.db.Model(&models.Device{}).Where("1 = 1").Update("model", "T54W")
	cfg := func(ts devSecTenant) string {
		t.Helper()
		code, body := get("/provision/" + ts.tenant.UUID.String() + "/" + ts.secret + "/" + ts.device.MAC + ".cfg")
		if code != 200 {
			t.Fatalf("config: %d %s", code, body)
		}
		for _, line := range strings.Split(body, "\n") {
			if strings.HasPrefix(line, "static.firmware.url") {
				return strings.TrimSpace(strings.TrimPrefix(line, "static.firmware.url ="))
			}
		}
		t.Fatal("no firmware line")
		return ""
	}
	one := addFirmware(t, call, "96.86.0.70", []byte("version one"))
	two := addFirmware(t, call, "96.86.0.75", []byte("version two"))
	path := func(r fwReply, rest string) string { return fmt.Sprintf("/fw/%d%s", r.Data.ID, rest) }
	url := func(r fwReply, v string) string {
		return "https://pbx.test/api/firmware/" + r.Data.UUID + "/T54W-" + v + ".rom"
	}
	check := func(when, a, b string) {
		t.Helper()
		if got := cfg(f.a); got != a {
			t.Errorf("%s: phone A is sent %q, want %q", when, got, a)
		}
		if got := cfg(f.b); got != b {
			t.Errorf("%s: phone B is sent %q, want %q", when, got, b)
		}
	}
	check("uploaded only", "", "")

	if code, r := call("POST", path(one, "/set-default"), nil); code != 200 || !r.Data.InUse || r.Data.Counts["waiting"] != 2 {
		t.Fatalf("put in use: %d %+v", code, r)
	}
	check("one in use", url(one, "96.86.0.70"), url(one, "96.86.0.70"))

	trial := path(two, fmt.Sprintf("/phones/%d", f.a.device.ID))
	if code, r := call("POST", trial, nil); code != 200 {
		t.Fatalf("trial: %d %s", code, r.Error)
	}
	check("trying two on A", url(two, "96.86.0.75"), url(one, "96.86.0.70"))
	if code, _ := call("DELETE", trial, nil); code != 200 {
		t.Fatal("ending the trial refused")
	}
	check("trial over", url(one, "96.86.0.70"), url(one, "96.86.0.70"))

	// Putting a version in use replaces the other, and ends trials.
	call("POST", path(one, fmt.Sprintf("/phones/%d", f.a.device.ID)), nil)
	if code, _ := call("POST", path(two, "/set-default"), nil); code != 200 {
		t.Fatal("put two in use")
	}
	check("two in use", url(two, "96.86.0.75"), url(two, "96.86.0.75"))
	if _, r := call("GET", path(one, ""), nil); r.Data.InUse {
		t.Error("both versions are in use")
	}
	if code, _ := call("DELETE", path(two, ""), nil); code != 409 {
		t.Errorf("a version in use was deleted: %d", code)
	}

	// A phone that says it runs the version is up to date.
	f.db.Model(&models.Device{}).Where("id = ?", f.b.device.ID).Update("user_agent", "Yealink SIP-T54W 96.86.0.75")
	if _, r := call("GET", path(two, ""), nil); r.Data.Counts["updated"] != 1 || r.Data.Counts["waiting"] != 1 || len(r.Phones) != 2 {
		t.Errorf("states: %+v", r)
	}

	// Another model isn't sent it.
	f.db.Model(&models.Device{}).Where("id = ?", f.b.device.ID).Update("model", "T46U")
	check("B is another model", url(two, "96.86.0.75"), "")
	if code, _ := call("POST", path(two, fmt.Sprintf("/phones/%d", f.b.device.ID)), nil); code != 409 {
		t.Errorf("tried on the wrong model: %d", code)
	}

	if code, r := call("POST", path(two, "/set-default"), map[string]bool{"in_use": false}); code != 200 || r.Data.InUse {
		t.Fatalf("stop: %d", code)
	}
	check("stopped", "", "")
	if code, _ := call("POST", path(two, "/tell"), nil); code != 503 {
		t.Errorf("telling phones with no phone system: %d", code)
	}
}

// Phones also ask for their model's file and boot files. Those misses must
// not get them blocked as if they were guessing.
func TestSharedPhoneFile(t *testing.T) {
	for name, want := range map[string]bool{
		"001565aabbcc.cfg": false, "00-15-65-aa-bb-cc": false, "cfg001565aabbcc.xml": false, "SEP001565AABBCC.cnf.xml": false,
		"y000000000108.cfg": true, "cfggxp2130.xml": true, "cfg.xml": true, "000000000000.cfg": true, "001565aabbcc.boot": true,
	} {
		if got := sharedPhoneFile(name); got != want {
			t.Errorf("%s = %v", name, got)
		}
	}
}
