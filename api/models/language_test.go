package models

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLanguageSetting(t *testing.T) {
	db := settingsDB(t, "language")
	old := PromptsRoot
	PromptsRoot = t.TempDir()
	defer func() { PromptsRoot = old }()
	put := func(p string) string {
		p = filepath.Join(PromptsRoot, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	ten, other := Tenant{Name: "A", Domain: "a.test"}, Tenant{Name: "B", Domain: "b.test"}
	db.Create(&ten)
	db.Create(&other)
	for _, p := range []string{"en/us/callie", "fr/ca/june", "tenants/1/es/mx/ana"} {
		put(p + "/digits/8000/1.wav")
		put(p + "/ivr/8000/ivr-hello.wav")
	}
	englishOnly := put("en/us/callie/ivr/8000/ivr-extra.wav")
	put("tenants/1/fr/ca/june/ivr/ivr-mine.wav")
	put("fr/ca/june/ivr/8000/ivr-mine.wav")
	put("tenants/1/de/de/anna/ivr/ivr-hello.wav") // no digits: not a pack
	put("music/8000/default/digits/x.wav")

	var got []string
	for _, o := range LanguageOptions(ten.ID) {
		got = append(got, o.Value+"="+o.Label)
	}
	want := "auto=The server's own|en/us/callie=English (United States), Callie|fr/ca/june=French (Canada), June|es/mx/ana=Spanish (Mexico), Ana: your sounds"
	if strings.Join(got, "|") != want {
		t.Errorf("options:\n%s\nwant\n%s", strings.Join(got, "|"), want)
	}

	set := func(id uint, v string) error {
		return SetSettingValue(db, SettingScopeTenant, id, SettingsCallHandling, SetCHLanguage, SettingSet{Value: json.RawMessage(`"` + v + `"`)})
	}
	if Language(db, ten.ID, nil) != "" || LanguageVars(ten.ID, "") != nil {
		t.Error("no language set should change nothing")
	}
	for _, bad := range []string{"xx/yy/zz", "../../etc", "de/de/anna", "tenants/1/greetings"} {
		if set(ten.ID, bad) == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	if set(other.ID, "es/mx/ana") == nil {
		t.Error("another tenant's own pack was accepted")
	}
	if err := set(ten.ID, "fr/ca/june"); err != nil {
		t.Fatal(err)
	}
	db.Create(&Extension{TenantID: ten.ID, Extension: "1001", Language: "es/mx/ana"})
	db.Create(&Extension{TenantID: ten.ID, Extension: "1002", Language: "it/it/gone"})
	for number, want := range map[string]string{"": "fr/ca/june", "9999": "fr/ca/june", "1001": "es/mx/ana", "1002": "fr/ca/june"} {
		if got := ExtensionLanguage(db, ten.ID, number); got != want {
			t.Errorf("extension %q: %q, want %q", number, got, want)
		}
	}
	if d := PackDir(ten.ID, "es/mx/ana"); d != filepath.Join(PromptsRoot, "tenants/1/es/mx/ana") {
		t.Errorf("own pack dir: %s", d)
	}

	for _, c := range []struct{ pack, prompt, want string }{
		{"fr/ca/june", "ivr/ivr-hello.wav", "ivr/ivr-hello.wav"},
		{"fr/ca/june", "ivr/ivr-mine.wav", filepath.Join(PromptsRoot, "tenants/1/fr/ca/june/ivr/ivr-mine.wav")},
		{"fr/ca/june", "ivr/ivr-extra.wav", strings.Replace(englishOnly, "8000/", "", 1)},
		{"fr/ca/june", "ivr/ivr-nowhere.wav", "ivr/ivr-nowhere.wav"},
		{"", "ivr/ivr-extra.wav", "ivr/ivr-extra.wav"},
	} {
		if got := PromptFile(ten.ID, c.pack, c.prompt); got != c.want {
			t.Errorf("%s in %q: %s, want %s", c.prompt, c.pack, got, c.want)
		}
	}

	if err := os.RemoveAll(filepath.Join(PromptsRoot, "fr")); err != nil {
		t.Fatal(err)
	}
	if got := Language(db, ten.ID, nil); got != "" {
		t.Errorf("a removed pack still counts: %q", got)
	}
}
