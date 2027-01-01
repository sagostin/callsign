package models

import (
	"strings"
	"testing"
	"time"
)

var profileTestDay = time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)

func TestReadClockRule(t *testing.T) {
	change := func(m time.Month, week int, hour int) clockChange { return clockChange{m, week, time.Sunday, hour} }
	for zone, want := range map[string]clockRule{
		"America/New_York": {offset: -18000, summer: true, start: change(3, 2, 2), end: change(11, 1, 2)},
		"Europe/London":    {offset: 0, summer: true, start: change(3, 5, 1), end: change(10, 5, 2)},
		"Europe/Dublin":    {offset: 0, summer: true, start: change(3, 5, 1), end: change(10, 5, 2)},
		"Europe/Berlin":    {offset: 3600, summer: true, start: change(3, 5, 2), end: change(10, 5, 3)},
		"Australia/Sydney": {offset: 36000, summer: true, start: change(10, 1, 2), end: change(4, 1, 3)},
		"Asia/Kolkata":     {offset: 19800},
		"America/Phoenix":  {offset: -25200},
		"UTC":              {},
		// Half an hour of summer time is more than phones can be told.
		"Australia/Lord_Howe": {offset: 39600},
	} {
		loc, err := time.LoadLocation(zone)
		if err != nil {
			t.Fatal(err)
		}
		if got := readClockRule(loc, profileTestDay); got != want {
			t.Errorf("%s = %+v, want %+v", zone, got, want)
		}
		if july := readClockRule(loc, profileTestDay.AddDate(0, -5, 0)); want.summer && july != want {
			t.Errorf("%s in July = %+v, want %+v", zone, july, want)
		}
	}
}

func renderSeed(t *testing.T, key string, p *DeviceProfile) string {
	t.Helper()
	items, err := SeedDeviceTemplates()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.Key != "fusionpbx/"+key {
			continue
		}
		dev := &Device{MAC: "001565aabbcc", Manufacturer: it.Manufacturer, Profile: p}
		for n := 1; n <= 2; n++ {
			dev.Lines = append(dev.Lines, DeviceLine{LineNumber: n, Extension: &Extension{Extension: "100" + string(rune('0'+n))}, LineType: "line", Enabled: true})
		}
		vars := BuildProvisioningVariables(dev, &DeviceTemplate{Manufacturer: it.Manufacturer, ConfigTemplate: it.ConvertedText}, &Tenant{Domain: "acme.test"}, profileTestDay)
		out, err := RenderDeviceTemplate(it.ConvertedText, vars)
		if err != nil {
			t.Fatalf("%s: %v", key, err)
		}
		return out
	}
	t.Fatalf("no template %s", key)
	return ""
}

// The settings file each maker's phones get for the same profile.
func TestProfileSettingsReachPhones(t *testing.T) {
	profile := &DeviceProfile{
		Timezone: "Europe/Berlin", Language: "de", DateFormat: "DD/MM/YYYY", TimeFormat: "24h", DefaultVolume: 10,
		SupportedCodecs: "PCMA,G722,opus", EncryptionEnabled: true, VADEnabled: true, T38Enabled: true,
	}
	yealink := []string{"local_time.time_zone = +1\n", "local_time.summer_time = 1\n", "local_time.dst_time_type = 1\n", "local_time.start_time = 3/5/7/2\n",
		"local_time.end_time = 10/5/7/3\n", "local_time.time_format = 1\n", "local_time.date_format = 3\n", "voice.vad = 1\n", "voice.echo_cancellation = 0\n",
		"call_waiting.enable = 0\n"}
	poly := []string{`tcpIpApp.sntp.gmtOffset="3600"`, `daylightSavings.enable="1"`, `start.month="3"`, `start.dayOfWeek="1"`, `start.dayOfWeek.lastInMonth="1"`,
		`stop.month="10"`, `stop.time="3"`, `24HourClock="1"`, `date.format="DD/MM/YYYY"`, `vadEnable="1"`, `aec.hs.enable="0"`, `callWaiting.enable="0"`,
		`codecPref.G711_A="1"`, `codecPref.G722="2"`, `codecPref.Opus="3"`, `codecPref.G711_Mu="0"`, `codecPref.G729_AB="0"`, `srtp.offer="1"`, `srtp.require="0"`}
	gxp := []string{"<P64>customize</P64>", "<P246>STD-1DST-2,M3.5.0/02:00:00,M10.5.0/03:00:00</P246>", "<P1362>de</P1362>", "<P102>2</P102>", "<P122>1</P122>",
		"<P91>1</P91>", "<P57>8</P57>", "<P58>9</P58>", "<P46>9</P46>", "<P451>8</P451>", "<P452>9</P452>", "<P50>1</P50>", "<P485>1</P485>", "<P183>1</P183>", "<P443>1</P443>"}
	cisco := []string{">GMT+01:00</Time_Zone>", ">start=3/-1/7/2:0:0;end=10/-1/7/3:0:0;save=1<", ">Yes</Daylight_Saving_Time_Enable>", ">24hr</Time_Format>",
		">day/month</Date_Format>", ">No</CW_Setting>", ">G711a</Preferred_Codec_2_>", ">G722</Second_Preferred_Codec_2_>", ">No</G729a_Enable_2_>", ">Yes</G722_Enable_1_>",
		">Yes</Silence_Supp_Enable_2_>", ">15</Ringer_Volume>"}
	snom := []string{">GER+1</timezone>", ">Deutsch</language>", ">on</time_24_format>", ">off</date_us_format>", ">off</call_waiting>", ">15</vol_ringer>",
		">pcma,g722,telephone-event</codec_priority_list>", ">on</user_srtp>", ">optional</user_savp>"}
	fanvil := []string{"<TimeZone>4</TimeZone>", "<TimeZoneName>UTC+1</TimeZoneName>", "<Enable_DST>2</Enable_DST>", "<DST_Fixed_Type>2</DST_Fixed_Type>",
		"<DSTStartMon>3</DSTStartMon>", "<DSTStartWeek>5</DSTStartWeek>", "<DSTStartWday>0</DSTStartWday>", "<DSTEndHour>3</DSTEndHour>",
		"<TimeDisplayStyle>0</TimeDisplayStyle>", "<CallWaiting>0</CallWaiting>", "<VAD>1</VAD>"}
	with := func(a []string, b ...string) []string { return append(append([]string{}, a...), b...) }
	named := with(yealink, "force.voice.ring_vol = 15\n", "lang.gui= German\n")
	for key, want := range map[string][]string{
		"yealink/t31g": with(yealink, "voice.ring_vol= 15\n", "lang.gui = German\n", "account.1.codec.1.enable = 0\n", "account.1.codec.2.priority = 1\n",
			"account.2.codec.1.enable = 0\n", "account.2.codec.2.priority = 1\n", "account.2.codec.6.priority = 2\n", "account.2.codec.5.enable = 0\n", "account.2.srtp_encryption = 1\n"),
		"yealink/t43u": named,
		"yealink/t46u": named,
		"yealink/t54w": with(named, "account.2.codec.pcmu.enable= 0\n", "account.2.codec.pcma.priority= 1\n", "account.1.codec.opus.priority = 3\n", "account.1.srtp_encryption= 1\n"),
		"yealink/t57w": with(named, "account.2.codec.pcmu.enable = 0\n", "account.2.codec.pcma.priority = 1\n", "account.10.codec.opus.priority = 3\n", "account.10.codec.g729.enable = 0\n"),

		"polycom/vvx450": poly,
		"polycom/ccx500": poly,

		"grandstream/gxp2100": gxp,
		"grandstream/gxp21xx": with(gxp, "<P1851>8</P1851>", "<P1885>1</P1885>"),
		"grandstream/ht802": {"<P64>customize</P64>", "<P246>STD-1DST-2,M3.5.0/02:00:00,M10.5.0/03:00:00</P246>", "<P91>1</P91>", "<P57>8</P57>", "<P58>123</P58>",
			"<P757>8</P757>", "<P814>123</P814>", "<P750>1</P750>", "<P228>0</P228>", "<P824>1</P824>", "<P443>1</P443>"},

		"cisco/8841":    with(cisco, ">OPUS</Third_Preferred_Codec_10_>", ">Yes</OPUS_Enable_1_>"),
		"cisco/spa504g": with(cisco, ">Unspecified</Third_Preferred_Codec_1_>"), // has no Opus
		"snom/D785":     snom,
		"snom/7xx":      snom,
		"fanvil/x4u":    with(fanvil, "<VoiceCodecMap>PCMA,G722,OPUS</VoiceCodecMap>"),
		"fanvil/x3u":    with(fanvil, "<VoiceCodecMap>PCMA,G722</VoiceCodecMap>"),
	} {
		out := renderSeed(t, key, profile)
		for _, w := range want {
			if !strings.Contains(out, w) {
				t.Errorf("%s: no %q", key, strings.TrimSpace(w))
			}
		}
	}

	// Overrides typed into the profile still win.
	over := *profile
	over.ConfigOverrides = `{"yealink_time_zone": "-3"}`
	if out := renderSeed(t, "yealink/t54w", &over); !strings.Contains(out, "local_time.time_zone = -3\n") {
		t.Error("the profile's override lost to its time zone")
	}
	// Places without summer time, and half hours.
	india := &DeviceProfile{Timezone: "Asia/Kolkata"}
	for key, want := range map[string]string{
		"yealink/t54w":        "local_time.time_zone = +5:30\n",
		"polycom/vvx450":      `daylightSavings.enable="0"`,
		"grandstream/gxp21xx": "<P246>STD-5:30</P246>",
		"cisco/8841":          ">No</Daylight_Saving_Time_Enable>",
		"fanvil/x4u":          "<TimeZone>22</TimeZone>",
	} {
		if !strings.Contains(renderSeed(t, key, india), want) {
			t.Errorf("India on %s: no %q", key, strings.TrimSpace(want))
		}
	}
}

func TestProfileSettingsTaken(t *testing.T) {
	items, err := SeedDeviceTemplates()
	if err != nil {
		t.Fatal(err)
	}
	for _, it := range items {
		if it.UpstreamPaths == nil {
			continue // blank, for an admin's own settings
		}
		taken := strings.Join(ProfileSettingsTaken(it.Manufacturer, it.ConvertedText), " ")
		for _, always := range []string{"timezone", "supported_codecs", "call_waiting_enabled"} {
			if !strings.Contains(taken, always) {
				t.Errorf("%s doesn't take %s (%s)", it.Key, always, taken)
			}
		}
		t.Log(it.Key, taken)
	}
	if got := ProfileSettingsTaken("Yealink", "local_time.time_zone = +1"); len(got) != 0 {
		t.Errorf("a template with fixed values takes %v", got)
	}
	if got := ProfileSettingsTaken("Acme", "{{$.Settings.yealink_time_zone}}"); len(got) != 0 {
		t.Errorf("an unknown maker takes %v", got)
	}
}

func TestMigrateDeviceProfileAudio(t *testing.T) {
	db := seedTestDB(t)
	if err := db.AutoMigrate(&DeviceProfile{}, &AppMigration{}); err != nil {
		t.Fatal(err)
	}
	volumes := func() (out []int, vad int64) {
		db.Model(&DeviceProfile{}).Order("id").Pluck("default_volume", &out)
		db.Model(&DeviceProfile{}).Where("vad_enabled = ?", true).Count(&vad)
		return
	}
	db.Create(&DeviceProfile{Name: "never chosen", DefaultVolume: 7, VADEnabled: true})
	db.Create(&DeviceProfile{Name: "chosen", DefaultVolume: 4})
	for i := 0; i < 2; i++ {
		if err := MigrateDeviceProfileAudio(db); err != nil {
			t.Fatal(err)
		}
	}
	if v, vad := volumes(); len(v) != 2 || v[0] != 0 || v[1] != 4 || vad != 0 {
		t.Fatalf("volumes %v, silence detection on %d", v, vad)
	}
	// Once only: a later choice of the same values stays.
	db.Model(&DeviceProfile{}).Where("id = 1").Updates(map[string]interface{}{"default_volume": 7, "vad_enabled": true})
	if err := MigrateDeviceProfileAudio(db); err != nil {
		t.Fatal(err)
	}
	if v, vad := volumes(); v[0] != 7 || vad != 1 {
		t.Fatalf("a later choice was cleared: %v, %d", v, vad)
	}
}
