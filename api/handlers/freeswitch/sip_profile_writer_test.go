package freeswitch

import (
	"encoding/xml"
	"strings"
	"testing"

	"callsign/models"
)

func TestDisabledSettingsAreNotParams(t *testing.T) {
	w := NewProfileWriter(t.TempDir())
	out := w.GenerateProfileXML(
		&models.SIPProfile{ProfileName: "external", Enabled: true},
		[]models.SIPProfileSetting{
			{SettingName: "sip-port", SettingValue: "5080", Enabled: true},
			{SettingName: "odbc-dsn", SettingValue: "$${dsn}", Enabled: false},
			{SettingName: "x--y", SettingValue: "a-->b", Enabled: false},
		},
		nil,
	)
	var doc struct {
		Settings struct {
			Params []struct {
				Name string `xml:"name,attr"`
			} `xml:"param"`
		} `xml:"settings"`
		Domains struct {
			Domain []struct {
				Alias string `xml:"alias,attr"`
			} `xml:"domain"`
		} `xml:"domains"`
	}
	if err := xml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("profile XML does not parse: %v\n%s", err, out)
	}
	if len(doc.Settings.Params) != 1 || doc.Settings.Params[0].Name != "sip-port" {
		t.Fatalf("params = %+v, want only sip-port\n%s", doc.Settings.Params, out)
	}
	if !strings.Contains(out, "disabled: param name=\"odbc-dsn\"") {
		t.Errorf("disabled setting not kept as a comment:\n%s", out)
	}
	if len(doc.Domains.Domain) != 1 || doc.Domains.Domain[0].Alias != "false" {
		t.Errorf("external default domain should not alias: %+v", doc.Domains.Domain)
	}
}
