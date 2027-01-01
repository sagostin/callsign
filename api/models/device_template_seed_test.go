package models

import (
	"strings"
	"testing"
	"time"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func seedTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=private"),
		&gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&DeviceTemplate{}, &DeviceTemplateSource{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func sampleVars(manufacturer string) ProvisioningVariables {
	server := "pbx.example.test"
	line := func(n int, user, pass, name string) LineVariables {
		return LineVariables{LineNumber: n, Extension: user, UserID: user, AuthUser: user, Password: pass,
			DisplayName: name, Label: name, Server: server, Servers: map[int]string{1: server},
			Port: 5060, Transport: "udp", RegisterExpires: 120, Enabled: true}
	}
	return ProvisioningVariables{
		MAC: "001565aabbcc", DeviceName: "Front desk", Manufacturer: manufacturer,
		Server: server, Domain: server, ServerPort: 5060, Transport: "udp",
		Timestamp: time.Unix(1700000000, 0),
		Lines: map[int]LineVariables{
			1: line(1, "1001", "s3cr3t-pass-1001", "Alice"),
			2: line(2, "1002", "s3cr3t-pass-1002", "Bob"),
		},
		Keys: map[string][]KeyVariables{
			"line":   {{ID: 3, Category: "line", Type: "blf", Line: "1", Value: "1003", Label: "Carol"}},
			"memory": {{ID: 1, Category: "memory", Type: "speed dial", Line: "1", Value: "5551234", Label: "Lobby"}},
		},
		Settings: FusionPBXDefaultSettings(),
	}
}

// Every imported template parses, renders, and puts line 1's SIP
// credentials and server into the output.
func TestSeedTemplatesRender(t *testing.T) {
	items, err := SeedDeviceTemplates()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) < 10 {
		t.Fatalf("expected the FusionPBX templates to be embedded, got %d", len(items))
	}
	for _, it := range items {
		if it.UpstreamPaths == nil {
			continue // CallSign's own: empty until a profile fills it
		}
		t.Run(it.Key, func(t *testing.T) {
			out, err := RenderDeviceTemplate(it.ConvertedText, sampleVars(it.Manufacturer))
			if err != nil {
				t.Fatal(err)
			}
			for _, want := range []string{"1001", "s3cr3t-pass-1001", "pbx.example.test"} {
				if !strings.Contains(out, want) {
					t.Errorf("rendered config lacks %q", want)
				}
			}
			if strings.Contains(out, "<no value>") {
				t.Errorf("rendered config contains <no value>")
			}
			if strings.Contains(out, "{$") {
				t.Errorf("rendered config still contains Smarty syntax")
			}
			if it.RawText == "" || it.UpstreamCommit == "" {
				t.Errorf("missing upstream raw text or commit")
			}
		})
	}
}

func TestYealinkT54WRendersAccount(t *testing.T) {
	items, _ := SeedDeviceTemplates()
	var text string
	for _, it := range items {
		if it.Key == "fusionpbx/yealink/t54w" {
			text = it.ConvertedText
		}
	}
	if text == "" {
		t.Fatal("t54w template missing")
	}
	out, err := RenderDeviceTemplate(text, sampleVars("Yealink"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "#!version:1.0.0.1\n") {
		t.Errorf("Yealink config must start with the version header, got %q", out[:40])
	}
	for _, want := range []string{
		"account.1.enable = 1",
		"account.1.auth_name = 1001",
		"account.1.password = s3cr3t-pass-1001",
		"account.1.sip_server.1.address = pbx.example.test",
		"account.2.auth_name = 1002",
		"account.1.codec.pcmu.enable= 1", // FusionPBX default yealink_codec_pcmu_enable=true
	} {
		if !strings.Contains(out, want) {
			t.Errorf("rendered T54W config lacks %q", want)
		}
	}
}

func TestSeedSystemDeviceTemplatesIdempotent(t *testing.T) {
	db := seedTestDB(t)
	items, _ := SeedDeviceTemplates()

	for i := 0; i < 2; i++ {
		if err := SeedSystemDeviceTemplates(db); err != nil {
			t.Fatal(err)
		}
	}
	var n, srcN int64
	db.Model(&DeviceTemplate{}).Where("tenant_id IS NULL").Count(&n)
	db.Model(&DeviceTemplateSource{}).Count(&srcN)
	if int(n) != len(items) || int(srcN) != len(items) {
		t.Fatalf("after two seeds: %d templates, %d sources, want %d each", n, srcN, len(items))
	}

	load := func(key string) DeviceTemplate {
		var tm DeviceTemplate
		if err := db.Unscoped().Where("source_key = ? AND tenant_id IS NULL", key).First(&tm).Error; err != nil {
			t.Fatal(err)
		}
		return tm
	}
	a, b, c := items[0], items[1], items[2]

	// a: untouched but seeded from an older version -> updated.
	db.Model(&DeviceTemplate{}).Where("source_key = ?", a.Key).Updates(map[string]interface{}{
		"config_template": "old seed", "source_hash": sha256Hex("old seed"), "source_version": 0,
	})
	// b: edited by an admin -> kept.
	db.Model(&DeviceTemplate{}).Where("source_key = ?", b.Key).Updates(map[string]interface{}{
		"config_template": "edited by admin", "source_version": 0,
	})
	// c: deleted by an admin -> not recreated.
	db.Where("source_key = ?", c.Key).Delete(&DeviceTemplate{})
	// a tenant copy of a -> never touched.
	tenantID := uint(7)
	tenantCopy := DeviceTemplate{TenantID: &tenantID, Name: "Mine", ConfigTemplate: "tenant text",
		SourceKey: a.Key, SourceVersion: 0, SourceHash: sha256Hex("tenant text")}
	db.Create(&tenantCopy)

	if err := SeedSystemDeviceTemplates(db); err != nil {
		t.Fatal(err)
	}

	if got := load(a.Key); got.ConfigTemplate != a.ConvertedText || got.SourceVersion != a.Version {
		t.Errorf("untouched older template was not updated")
	}
	if got := load(b.Key); got.ConfigTemplate != "edited by admin" {
		t.Errorf("edited template was overwritten")
	}
	if got := load(c.Key); !got.DeletedAt.Valid {
		t.Errorf("deleted template was recreated")
	}
	var tc DeviceTemplate
	db.First(&tc, tenantCopy.ID)
	if tc.ConfigTemplate != "tenant text" {
		t.Errorf("tenant template was modified")
	}

	// Annotation: b is modified and an update is available; a is clean.
	list := []DeviceTemplate{load(a.Key), load(b.Key)}
	AnnotateDeviceTemplates(db, list)
	if list[0].Modified || list[0].UpdateAvailable {
		t.Errorf("seeded template reported as modified")
	}
	if !list[1].Modified || !list[1].UpdateAvailable {
		t.Errorf("edited template not reported as modified with update available: %+v", list[1])
	}
}

func TestBuildProvisioningVariables(t *testing.T) {
	ext := &Extension{Extension: "1001", Password: "pw-1001", EffectiveCallerIDName: "Alice"}
	device := &Device{
		MAC: "001565aabbcc", Manufacturer: "Grandstream",
		Lines: []DeviceLine{
			{LineNumber: 1, Extension: ext, LineType: "line", Enabled: true},
			{LineNumber: 2, LineType: "blf", BLFExtension: "1005", Label: "Eve", Enabled: true},
			{LineNumber: 3, LineType: "line", Enabled: false},
		},
		Profile: &DeviceProfile{NTPServer: "ntp.example.test", ConfigOverrides: `{"grandstream_lcd_backlight": "3", "n": 5}`},
	}
	vars := BuildProvisioningVariables(device, &DeviceTemplate{Name: "T"}, &Tenant{Domain: "acme.test"}, time.Now())

	l1, ok := vars.Lines[1]
	if !ok || l1.UserID != "1001" || l1.Password != "pw-1001" || l1.Server != "acme.test" || l1.DisplayName != "Alice" {
		t.Fatalf("line 1 = %+v", l1)
	}
	if l1.RegisterExpires != 2 {
		t.Errorf("Grandstream register expires should be in minutes, got %d", l1.RegisterExpires)
	}
	if _, ok := vars.Lines[2]; ok {
		t.Errorf("BLF line must not be a SIP account")
	}
	if _, ok := vars.Lines[3]; ok {
		t.Errorf("disabled line rendered")
	}
	if k := vars.Key("line", 2); k.Type != "11" || k.Value != "1005" {
		t.Errorf("BLF key = %+v", k)
	}
	if vars.Settings["ntp_server_primary"] != "ntp.example.test" || vars.Settings["grandstream_lcd_backlight"] != "3" || vars.Settings["n"] != "5" {
		t.Errorf("profile overrides not applied")
	}
}

func TestProvisioningFuncs(t *testing.T) {
	tmpl := `{{if truthy "false"}}x{{end}}{{if truthy "true"}}T{{end}}{{if isset ""}}x{{end}}` +
		`{{substr "001565aabbcc" -6}} {{add 2 3}} {{upper "udp"}} {{range $i := seq 1 3}}{{$i}}{{end}} ` +
		`{{$m := dict "a" "A"}}{{index $m "a"}}{{if numle 6 "6"}}<={{end}}{{if eqs 5 "5"}}={{end}}`
	out, err := RenderDeviceTemplate(tmpl, ProvisioningVariables{})
	if err != nil {
		t.Fatal(err)
	}
	if want := "Taabbcc 5 UDP 123 A<=="; out != want {
		t.Errorf("got %q want %q", out, want)
	}
}
