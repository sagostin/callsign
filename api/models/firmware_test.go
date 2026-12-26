package models

import (
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

func TestFirmwareFits(t *testing.T) {
	for _, tc := range []struct {
		maker, models, phoneMaker, phoneModel string
		want                                  bool
	}{
		{"Yealink", "T46U", "yealink", "Yealink SIP-T46U", true},
		{"Yealink", "T43U, T46U", "Yealink", "t46u", true},
		{"Yealink", "T46U", "Yealink", "T46S", false},
		{"Yealink", "T46U", "Grandstream", "T46U", false},
		{"Yealink", "T46U", "Yealink", "", false},
		{"Yealink", "", "Yealink", "T46U", false},
		{"Grandstream", "GXP21xx", "Grandstream", "GXP2130", true},
		{"Grandstream", "GXP21xx", "Grandstream", "GXP2130W", true},
		{"Grandstream", "GXP21xx", "Grandstream", "GXP21300", false},
		{"Grandstream", "GXP21xx", "Grandstream", "GXP1625", false},
		{"Grandstream", "GXP21xx", "Grandstream", "GXP21xx", true},
		{"Grandstream", "GXP2130", "Grandstream", "GXP21xx", false},
	} {
		f := Firmware{Manufacturer: tc.maker, Model: tc.models}
		if got := f.Fits(tc.phoneMaker, tc.phoneModel); got != tc.want {
			t.Errorf("%s %q fits %s %q = %v", tc.maker, tc.models, tc.phoneMaker, tc.phoneModel, got)
		}
	}
	family, one := Firmware{Manufacturer: "Grandstream", Model: "GXP21xx"}, Firmware{Manufacturer: "Grandstream", Model: "GXP2130"}
	if !family.Overlaps(&one) || !one.Overlaps(&family) {
		t.Error("a family and one of its models should overlap")
	}
}

func TestAgentHasVersion(t *testing.T) {
	for _, tc := range []struct {
		agent, version string
		want           bool
	}{
		{"Yealink SIP-T46U 108.86.0.45 00:15:65:aa:bb:cc", "108.86.0.45", true},
		{"Yealink SIP-T46U 108.86.0.45", "108.86.0.4", false},
		{"Yealink SIP-T46U 108.86.0.45", "8.86.0.45", false},
		{"Cisco/SPA504G-7.6.2", "7.6.2", true},
		{"Cisco/SPA504G-7.6.2c", "7.6.2", false},
		{"Cisco/SPA504G-7.6.2c", "7.6.2C", true},
		{"Grandstream Model HW GXP2130 SW 1.0.11.79 DevId 000b82", "1.0.11.79", true},
		{"", "1.0", false},
		{"anything", "", false},
	} {
		if got := AgentHasVersion(tc.agent, tc.version); got != tc.want {
			t.Errorf("%q has %q = %v", tc.agent, tc.version, got)
		}
	}
}

func seedText(t *testing.T, key string) *DeviceTemplate {
	t.Helper()
	items, err := SeedDeviceTemplates()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Key == key {
			return &DeviceTemplate{ConfigTemplate: it.ConvertedText, ConfigType: it.ConfigType, Manufacturer: it.Manufacturer, Model: it.Model}
		}
	}
	t.Fatalf("no template %s", key)
	return nil
}

// Each make is told of a file in its own form, and of nothing at all when
// no version is chosen.
func TestPhoneURLs(t *testing.T) {
	id := uuid.MustParse("11111111-2222-3333-4444-555555555555")
	const dir = "/api/provision/tenant/secret/"
	for _, tc := range []struct {
		key, base, file string
		with, without   []string
	}{
		{"fusionpbx/yealink/t46u", "https://pbx.test", "T46U.rom",
			[]string{"static.firmware.url = https://pbx.test/api/firmware/" + id.String() + "/T46U.rom\n",
				"static.auto_provision.server.url = https://pbx.test/api/provision/tenant/secret/001565aabbcc.cfg\n"},
			[]string{"static.firmware.url = \n"}},
		{"fusionpbx/yealink/t31g", "https://pbx.test", "T31.rom",
			[]string{"\nfirmware.url = https://pbx.test/api/firmware/" + id.String() + "/T31.rom\n"},
			[]string{"\nfirmware.url = \n"}},
		{"fusionpbx/grandstream/gxp21xx", "https://pbx.test", "gxp2130fw.bin",
			[]string{"<P212>2</P212>", "<P192>pbx.test/api/firmware/" + id.String() + "/gxp21xx/1.0.11.79</P192>",
				"<P237>pbx.test/api/provision/tenant/secret</P237>"},
			[]string{"<P192></P192>"}},
		{"fusionpbx/grandstream/gxp2100", "http://10.0.0.5:8080", "gxp2100fw.bin",
			[]string{"<P212>1</P212>", "<P192>10.0.0.5:8080/api/firmware/" + id.String() + "</P192>"},
			[]string{"<P192></P192>"}},
		{"fusionpbx/grandstream/ht802", "http://10.0.0.5:8080", "ht802fw.bin",
			[]string{"<P212>1</P212>", "<P192>10.0.0.5:8080/api/firmware/" + id.String() + "/ht802/1.0.11.79</P192>"},
			[]string{"<P192></P192>"}},
		{"fusionpbx/cisco/spa504g", "https://pbx.test", "spa.bin",
			[]string{">https://pbx.test/api/firmware/" + id.String() + "/spa.bin</Upgrade_Rule>", ">Yes</Upgrade_Enable>",
				">https://pbx.test/api/provision/tenant/secret/001565aabbcc.xml</Profile_Rule>"},
			[]string{"></Upgrade_Rule>"}},
		{"fusionpbx/snom/D785", "https://pbx.test", "snomD785.bin",
			[]string{"<firmware perm=\"RW\">https://pbx.test/api/firmware/" + id.String() + "/snomD785.bin</firmware>"},
			[]string{"<firmware perm=\"RW\"></firmware>"}},
	} {
		t.Run(tc.key, func(t *testing.T) {
			tmpl := seedText(t, tc.key)
			if !tmpl.TakesFirmware() {
				t.Error("the template should take firmware")
			}
			device := &Device{MAC: "001565aabbcc", Manufacturer: tmpl.Manufacturer, Model: tmpl.Model,
				Lines: []DeviceLine{{LineNumber: 1, Extension: &Extension{Extension: "1001", Password: "pw"}, LineType: "line", Enabled: true}}}
			for _, fw := range []*Firmware{{UUID: id, FileName: tc.file, Version: "1.0.11.79"}, nil} {
				vars := BuildProvisioningVariables(device, tmpl, &Tenant{Domain: "acme.test"}, time.Now())
				vars.SetPhoneURLs(device, tmpl, tc.base, dir, fw)
				out, err := RenderDeviceTemplate(tmpl.ConfigTemplate, vars)
				if err != nil {
					t.Fatal(err)
				}
				want := tc.with
				if fw == nil {
					want = tc.without
				}
				for _, w := range want {
					if !strings.Contains(out, w) {
						t.Errorf("firmware %v: lacks %q", fw != nil, w)
					}
				}
				if strings.Contains(out, "server.domain.local") || strings.Contains(out, "<P192>fm.grandstream") {
					t.Errorf("firmware %v: names another server", fw != nil)
				}
			}
		})
	}
	for _, key := range []string{"fusionpbx/polycom/vvx450", "fusionpbx/polycom/ccx500", "fusionpbx/cisco/8841", "fusionpbx/snom/7xx", "fusionpbx/fanvil/x3u"} {
		if seedText(t, key).TakesFirmware() {
			t.Errorf("%s has no place for a firmware file", key)
		}
	}
}

func TestProfileKeepsItsOwnFirmwareServer(t *testing.T) {
	tmpl := seedText(t, "fusionpbx/yealink/t46u")
	d := &Device{MAC: "001565aabbcc", Manufacturer: "Yealink", Model: "T46U",
		Profile: &DeviceProfile{ConfigOverrides: `{"yealink_firmware_url":"https://files.acme.test","yealink_firmware_t46u":"own.rom"}`}}
	vars := BuildProvisioningVariables(d, tmpl, &Tenant{Domain: "acme.test"}, time.Now())
	vars.SetPhoneURLs(d, tmpl, "https://pbx.test", "/p/", &Firmware{UUID: uuid.New(), FileName: "x.rom", Version: "1"})
	out, err := RenderDeviceTemplate(tmpl.ConfigTemplate, vars)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "static.firmware.url = https://files.acme.test/own.rom\n") {
		t.Error("the profile's own firmware server was replaced")
	}
}
