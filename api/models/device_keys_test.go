package models

import (
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestCleanDeviceKeys(t *testing.T) {
	good := []DeviceKey{
		{LineType: "blf", BLFExtension: " 1005 ", SpeedDial: "x", Label: " Eve "},
		{LineType: "blf", BLFExtension: "dnd+"}, {LineType: "blf", BLFExtension: "forward+1005"},
		{LineType: "blf", BLFExtension: "park+*5701"}, {LineType: "blf", BLFExtension: "flow+*30"},
		{LineType: "speed_dial", SpeedDial: "5551234"},
	}
	got, err := CleanDeviceKeys(good)
	if err != nil || len(got) != len(good) || got[0] != (DeviceKey{LineType: "blf", BLFExtension: "1005", Label: "Eve"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	for _, bad := range []DeviceKey{
		{LineType: "blf"}, {LineType: "blf", BLFExtension: "park+"}, {LineType: "blf", BLFExtension: "park+7"}, {LineType: "blf", BLFExtension: "flow+"},
		{LineType: "speed_dial", BLFExtension: "1005"}, {LineType: "line"}, {}, {LineType: "speed_dial", SpeedDial: "1", Label: "a\nb"},
	} {
		if _, err := CleanDeviceKeys([]DeviceKey{bad}); err == nil {
			t.Errorf("%+v was taken", bad)
		}
	}
	if _, err := CleanDeviceKeys(make([]DeviceKey, MaxProfileKeys+1)); err == nil {
		t.Error("too many keys were taken")
	}
}

func keyPhone() *Device {
	return &Device{MAC: "001565aabbcc",
		Lines: []DeviceLine{
			{LineNumber: 1, LineType: "line", Extension: &Extension{Extension: "1001", Password: "pw", EffectiveCallerIDName: "Tom & Jerry"}, Enabled: true},
			{LineNumber: 2, LineType: "blf", BLFExtension: "1005", Label: "Eve", Enabled: true},
			{LineNumber: 9, LineType: "blf", BLFExtension: "1009", Enabled: false},
		},
		Profile: &DeviceProfile{Keys: []DeviceKey{
			{LineType: "blf", BLFExtension: "1005", Label: "Eve again"}, // the phone has it already
			{LineType: "blf", BLFExtension: "park+*5701", Label: "Park <1>"},
			{LineType: "speed_dial", SpeedDial: "5551234", Label: "Lab & Co"},
			{LineType: "blf", BLFExtension: "dnd+", Label: "DND"},
		}},
	}
}

func TestProfileKeysComeAfterThePhonesOwn(t *testing.T) {
	var got []string
	for _, l := range linesWithProfileKeys(keyPhone()) {
		got = append(got, string(rune('0'+l.LineNumber))+":"+l.LineType+":"+l.BLFExtension+l.SpeedDial)
	}
	if want := "1:line: 2:blf:1005 3:blf:park+*5701 4:speed_dial:5551234 5:blf:dnd+1001"; strings.Join(got, " ") != want {
		t.Errorf("got  %s\nwant %s", strings.Join(got, " "), want)
	}

	// Without an extension there is no "own" to show.
	spare := keyPhone()
	spare.Lines = nil
	if n := len(linesWithProfileKeys(spare)); n != 3 {
		t.Errorf("spare phone has %d keys, want 3", n)
	}
}

// What each maker's phones are told, in their own codes, in a file that is
// still valid with an "&" or "<" in a name.
func TestKeysReachPhones(t *testing.T) {
	want := map[string][]string{
		"yealink": {"linekey.2.type = 16", "linekey.2.value = 1005", "linekey.3.value = park+*5701", "linekey.4.type = 13", "linekey.4.value = 5551234",
			"linekey.4.label = Lab & Co", "linekey.5.value = dnd+1001"},
		"poly": {`attendant.resourceList.1.address="1005"`, `attendant.resourceList.1.type="normal"`, `attendant.resourceList.2.address="park+*5701"`,
			`attendant.resourceList.2.type="automata"`, `attendant.resourceList.3.address="dnd+1001"`, `efk.efklist.1.action.string="5551234$Tinvite$"`,
			`efk.efklist.1.lineLabel="Lab &amp; Co"`},
		"grandstream": {"<P1365>11</P1365>", "<P1366>0</P1366>", "<P1468>1005</P1468>", "<P1367>11</P1367>", "<P1369>10</P1369>", "<P1471>Lab &amp; Co</P1471>",
			"<P1472>5551234</P1472>"},
		"cisco": {`<Extension_2_ group="Phone/Line_Key_2">Disabled</Extension_2_>`, ">fnc=blf+sd+cp;sub=1005@acme.test;ext=1005@acme.test;nme=Eve<",
			">fnc=sd;ext=5551234@acme.test;nme=Lab &amp; Co<", "sub=park+*5701@acme.test;ext=park+*5701@acme.test;nme=Park &lt;1&gt;<"},
		"snom":   {`<fkey idx="1" context="active" label="Eve"`, "blf sip:1005@acme.test", `<fkey idx="3" context="active" label="Lab &amp; Co"`, "speed 5551234"},
		"fanvil": {"<Value>1005@1/bc</Value>", "<Value>5551234@1/f</Value>", "<Title>Lab &amp; Co</Title>"},
	}
	items, err := SeedDeviceTemplates()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		dev := keyPhone()
		dev.Manufacturer = it.Manufacturer
		vars := BuildProvisioningVariables(dev, &DeviceTemplate{Manufacturer: it.Manufacturer, ConfigTemplate: it.ConvertedText, ConfigType: it.ConfigType},
			&Tenant{Domain: "acme.test"}, time.Now())
		out, err := RenderDeviceTemplate(it.ConvertedText, vars)
		if err != nil {
			t.Fatal(it.Key, err)
		}
		if it.Model != "HT802" && it.Model != "Gateway" { // adapters: no keys
			for _, w := range want[phoneMaker(it.Manufacturer)] {
				if !strings.Contains(out, w) {
					t.Errorf("%s: missing %s", it.Key, w)
				}
			}
		}
		if it.ConfigType != "xml" {
			continue
		}
		for d := xml.NewDecoder(strings.NewReader(out)); ; {
			if _, err := d.Token(); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Errorf("%s: not valid XML: %v", it.Key, err)
				break
			}
		}
	}
}
