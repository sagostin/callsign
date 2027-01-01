package models

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func gatewayFile(t *testing.T, d *Device, text, kind string) (string, []ConfigAddition) {
	t.Helper()
	tmpl := &DeviceTemplate{Manufacturer: d.Manufacturer, ConfigTemplate: text, ConfigType: kind}
	out, adds, err := RenderDevice(d, tmpl, BuildProvisioningVariables(d, tmpl, &Tenant{Domain: "hotel.test"}, time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	return out, adds
}

func room(port int, ext string) DeviceLine {
	return DeviceLine{LineNumber: port, Enabled: true, LineType: "line", Extension: &Extension{Extension: ext, Password: "pw-" + ext, EffectiveCallerIDName: "Tom & Jerry"}}
}

func TestGatewayPorts(t *testing.T) {
	d := &Device{MAC: "000b82aabbcc", Manufacturer: "Grandstream", Model: "Gateway", Ports: 48,
		Profile: &DeviceProfile{Keys: []DeviceKey{{LineType: "speed_dial", SpeedDial: "0"}}, ConfigAdditions: "P2 = admin\nP3 = a",
			PortAdditions: "# each room\nP{{add 1000 .Port}} = {{.UserID}}\nP{{add 2000 .Index}} = {{.Password}}\nP{{add 3000 .Port}} = {{.DisplayName}}"},
		ConfigAdditions: "P3 = b"}
	d.Lines = []DeviceLine{room(1, "101"), room(48, "148"), room(60, "160")}
	out, adds := gatewayFile(t, d, blankGateway().ConvertedText, "xml")
	for _, want := range []string{"<P2>admin</P2>", "<P3>b</P3>", "<P1001>101</P1001>", "<P1048>148</P1048>", "<P2000>pw-101</P2000>", "<P2047>pw-148</P2047>",
		"<P3001>Tom &amp; Jerry</P3001>",
		"<P1002></P1002>", "<P2046></P2046>"} { // emptied, so a room taken off signs out
		if !strings.Contains(out, want) {
			t.Errorf("no %s", want)
		}
	}
	if strings.Contains(out, "160") || strings.Contains(out, "<P3>a") || !strings.HasSuffix(out, "</config>\n</gs_provision>\n") {
		t.Errorf("file:\n%s", out)
	}
	if len(adds) != 2+3*48 {
		t.Errorf("%d additions", len(adds))
	}
}

// The profile, the device, the extension by device type (the exact model
// last), then the line.
func TestAdditionsOrder(t *testing.T) {
	l := room(1, "101")
	l.Extension.DeviceConfigs = []DeviceConfig{
		{Manufacturer: "yealink", Model: "T54W", Additions: "c = model\nd = model\ne = model"},
		{Manufacturer: "Yealink", Additions: "b = maker\nc = maker\nd = maker"},
		{Manufacturer: "Yealink", Model: "T31G", Additions: "e = other"},
		{Manufacturer: "Grandstream", Additions: "a = other"},
	}
	l.ConfigAdditions = "d = line{{.Port}}"
	d := &Device{MAC: "001565aabbcc", Manufacturer: "Yealink", Model: "T54W", Lines: []DeviceLine{l},
		Profile: &DeviceProfile{PortAdditions: "a = profile\nb = profile\nc = profile\nd = profile"}, PortAdditions: "b = device"}
	out, adds := gatewayFile(t, d, "a=1\r\n  b = 2\nab = 3", "cfg")
	if want := "a=profile\r\n  b = maker\nab = 3\nc = model\ne = model\nd = line1\n"; out != want {
		t.Errorf("got %q\nwant %q", out, want)
	}
	from := ""
	for _, a := range adds {
		from += fmt.Sprintf("%s:%s:%d:%v ", a.Name, a.From, a.Port, a.Replaced)
	}
	if from != "a:profile:1:true b:extension:1:true c:extension:1:false e:extension:1:false d:line:1:false " {
		t.Error(from)
	}
}

func TestAddToXML(t *testing.T) {
	for _, x := range []struct{ name, in, add, want string }{
		{"not in a comment", "<a><!-- <P1>0</P1> --><P1>1</P1><P11>2</P11></a>", "P1 = <9>", "<a><!-- <P1>0</P1> --><P1>&lt;9&gt;</P1><P11>2</P11></a>"},
		{"every place, empty too", `<flat-profile><X ua="na"/><X ua="na">1</X></flat-profile>`, "X = 2", `<flat-profile><X ua="na">2</X><X ua="na">2</X></flat-profile>`},
		{"attribute", `<PHONE><R reg.1.label="a" reg.1.label2="b"/></PHONE>`, "reg.1.label = c", `<PHONE><R reg.1.label="c" reg.1.label2="b"/></PHONE>`},
		{"new attribute", `<PHONE><R/></PHONE>`, "up.x = c", `<PHONE><R/><CALLSIGN up.x="c"/>` + "\n</PHONE>"},
		{"by idx", `<settings><phone-settings><n idx="1" perm="">a</n><n idx="2" perm="">b</n></phone-settings><tbook></tbook></settings>`, "n[2] = c\nn[3] = d",
			`<settings><phone-settings><n idx="1" perm="">a</n><n idx="2" perm="">c</n><n idx="3" perm="">d</n>` + "\n</phone-settings><tbook></tbook></settings>"},
		{"named items", `<gs_provision><config version="2"><item name="a.b">1</item></config></gs_provision>`, "a.b = 2\na.c = 3",
			`<gs_provision><config version="2"><item name="a.b">2</item><item name="a.c">3</item>` + "\n</config></gs_provision>"},
	} {
		adds, err := renderAdditions(x.add, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := addToXML(x.in, adds); got != x.want {
			t.Errorf("%s:\n got %s\nwant %s", x.name, got, x.want)
		}
	}
}

func TestAddToJSON(t *testing.T) {
	adds, _ := renderAdditions("on = true\nname = 12\nnew = 3", nil)
	got, err := addToJSON(`{"on": false, "name": "x"}`, adds)
	if err != nil || got != "{\n  \"name\": \"12\",\n  \"new\": \"3\",\n  \"on\": true\n}\n" {
		t.Errorf("%v %s", err, got)
	}
}

func TestCheckConfigAdditions(t *testing.T) {
	for text, want := range map[string]string{
		"":                             "",
		"a = b = c":                    "",
		"P{{.Port}} = {{.Password}}":   "",
		"{{if .Used}}\na = 1\n{{end}}": "",
		"a = 1\nb":                     `"b" isn't a setting: write it as name = value`,
		"a b = 1":                      `"a b" can't be the name of a setting`,
		"a = 1\nb = {{.Room}}":         "Line 2: there is no {{.Room}} here",
		"a = {{.Port":                  "Line 1: unclosed action",
		"{{if not .Used}}oops{{end}}":  `"oops" isn't a setting: write it as name = value`,
	} {
		got := ""
		if err := CheckConfigAdditions(text, true); err != nil {
			got = err.Error()
		}
		if got != want {
			t.Errorf("%q: %q, want %q", text, got, want)
		}
	}
	if err := CheckConfigAdditions("a = {{.Password}}", false); err == nil {
		t.Error("a whole device has no one password")
	}
}

// A name can't put a setting of its own in the file.
func TestNamesStayOnTheirLine(t *testing.T) {
	l := room(1, "101")
	l.Label = "x\nP2 = mine"
	d := &Device{Manufacturer: "Grandstream", Ports: 1, Lines: []DeviceLine{l}, PortAdditions: "P3 = {{.Label}}"}
	_, adds := gatewayFile(t, d, blankGateway().ConvertedText, "xml")
	if len(adds) != 1 || adds[0].Value != "x P2 = mine" {
		t.Errorf("%+v", adds)
	}
}
