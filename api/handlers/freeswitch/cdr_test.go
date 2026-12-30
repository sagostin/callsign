package freeswitch

import (
	"encoding/xml"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

func newCDRTestHandler(t *testing.T) *FSHandler {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	// One connection: each sqlite :memory: connection is its own empty
	// database, and journey steps are saved from another goroutine.
	if sqlDB, err := db.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.CallRecord{}, &models.CallEvent{}); err != nil {
		t.Fatal(err)
	}
	return &FSHandler{DB: db, Config: &config.Config{}}
}

// sampleCDR is trimmed from a real mod_xml_cdr post: variable values are
// URL-encoded, there is no top-level <times>, and the timestamps live in the
// variables and under <callflow><times>. The call was transferred, so there
// are two callflow blocks (current profile first).
const sampleCDR = `<?xml version="1.0"?>
<cdr core-uuid="8f7a1c2e-0000-4000-8000-000000000001" switchname="pbx1">
  <channel_data>
    <state>CS_REPORTING</state>
    <direction>inbound</direction>
    <state_number>11</state_number>
  </channel_data>
  <variables>
    <direction>inbound</direction>
    <uuid>3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e90</uuid>
    <domain_name>Acme.Example.com</domain_name>
    <user_name>1001</user_name>
    <caller_id_name>Alice%20%26%20Bob</caller_id_name>
    <caller_id_number>1001</caller_id_number>
    <destination_number>1002</destination_number>
    <hangup_cause>NORMAL_CLEARING</hangup_cause>
    <sip_term_status>200</sip_term_status>
    <sofia_profile_name>internal</sofia_profile_name>
    <start_epoch>1766300000</start_epoch>
    <start_uepoch>1766300000250000</start_uepoch>
    <answer_epoch>1766300005</answer_epoch>
    <answer_uepoch>1766300005500000</answer_uepoch>
    <bridge_epoch>1766300005</bridge_epoch>
    <bridge_uepoch>1766300005600000</bridge_uepoch>
    <end_epoch>1766300065</end_epoch>
    <end_uepoch>1766300065750000</end_uepoch>
    <duration>65</duration>
    <billsec>60</billsec>
    <progresssec>2</progresssec>
    <progressmsec>1850</progressmsec>
    <progress_mediamsec>0</progress_mediamsec>
    <answermsec>5020</answermsec>
    <rtp_audio_in_mos>4.371</rtp_audio_in_mos>
    <rtp_audio_in_media_packet_count>2990</rtp_audio_in_media_packet_count>
    <rtp_audio_in_skip_packet_count>10</rtp_audio_in_skip_packet_count>
    <rtp_use_codec_name>PCMU</rtp_use_codec_name>
    <remote_media_ip>203.0.113.20</remote_media_ip>
    <progress_mediasec>1</progress_mediasec>
  </variables>
  <callflow dialplan="XML" profile_index="2">
    <caller_profile>
      <caller_id_name>Alice</caller_id_name>
      <caller_id_number>1001</caller_id_number>
      <destination_number>1002</destination_number>
      <context>acme.example.com</context>
    </caller_profile>
    <times>
      <created_time>1766300003000000</created_time>
      <profile_created_time>1766300003000000</profile_created_time>
      <answered_time>1766300005500000</answered_time>
      <bridged_time>1766300005600000</bridged_time>
      <hangup_time>1766300065750000</hangup_time>
    </times>
  </callflow>
  <callflow dialplan="XML" profile_index="1">
    <caller_profile>
      <destination_number>2000</destination_number>
    </caller_profile>
    <times>
      <created_time>1766300000250000</created_time>
      <answered_time>0</answered_time>
      <hangup_time>0</hangup_time>
    </times>
  </callflow>
</cdr>`

func postCDR(t *testing.T, h *FSHandler, body, contentType string) int {
	t.Helper()
	app := fiber.New()
	app.Post("/api/freeswitch/cdr", h.HandleXMLCDR)
	req := httptest.NewRequest(http.MethodPost, "/api/freeswitch/cdr?uuid=a_3b1f6a3e", strings.NewReader(body))
	req.Header.Set("Content-Type", contentType)
	resp, err := app.Test(req)
	if err != nil {
		t.Fatal(err)
	}
	return resp.StatusCode
}

func TestHandleXMLCDRResolvesTenantAndTimes(t *testing.T) {
	h := newCDRTestHandler(t)
	h.DB.Create(&models.Tenant{Name: "Default", Domain: "default.example.com"})
	acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
	h.DB.Create(&acme)

	// encode=true: application/x-www-form-urlencoded "cdr=<url-encoded xml>"
	form := "cdr=" + url.QueryEscape(sampleCDR)
	if code := postCDR(t, h, form, "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	// mod_xml_cdr retry of the same call: acknowledged, not duplicated
	if code := postCDR(t, h, form, "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("duplicate status = %d", code)
	}

	var recs []models.CallRecord
	h.DB.Find(&recs)
	if len(recs) != 1 {
		t.Fatalf("records = %d, want 1", len(recs))
	}
	r := recs[0]
	if r.TenantID != acme.ID {
		t.Errorf("tenant = %d, want %d (from domain_name)", r.TenantID, acme.ID)
	}
	if r.CallerIDName != "Alice & Bob" {
		t.Errorf("caller name = %q", r.CallerIDName)
	}
	if r.Extension != "1001" || r.DestinationNumber != "1002" || r.SIPCode != 200 {
		t.Errorf("ext/dest/sip = %q/%q/%d", r.Extension, r.DestinationNumber, r.SIPCode)
	}
	if r.Duration != 65 || r.BillableSec != 60 || r.ProgressSec != 2 || r.ProgressMedia != 1 {
		t.Errorf("duration/billsec/progress = %d/%d/%d/%d", r.Duration, r.BillableSec, r.ProgressSec, r.ProgressMedia)
	}
	if r.PDDMs != 1850 || r.MOS != 4.37 {
		t.Errorf("pdd/mos = %d/%v, want 1850/4.37", r.PDDMs, r.MOS)
	}
	if r.PacketsIn != 2990 || r.PacketsLost != 10 || r.Codec != "PCMU" || r.RemoteMediaIP != "203.0.113.20" {
		t.Errorf("media = %d/%d %q %q", r.PacketsIn, r.PacketsLost, r.Codec, r.RemoteMediaIP)
	}
	want := func(name string, got *time.Time, us int64) {
		t.Helper()
		if got == nil || !got.Equal(time.UnixMicro(us)) {
			t.Errorf("%s = %v, want %v", name, got, time.UnixMicro(us))
		}
	}
	start := r.StartTime
	want("start", &start, 1766300000250000)
	want("answer", r.AnswerTime, 1766300005500000)
	want("bridge", r.BridgeTime, 1766300005600000)
	want("end", r.EndTime, 1766300065750000)
}

func TestCDRTimesFallBackToCallflow(t *testing.T) {
	x, err := parseXMLCDR(sampleCDR)
	if err != nil {
		t.Fatal(err)
	}
	x.Variables.StartEpoch, x.Variables.StartUepoch = "", ""
	x.Variables.AnswerEpoch, x.Variables.AnswerUepoch = "", ""
	x.Variables.BridgeEpoch, x.Variables.BridgeUepoch = "", ""
	x.Variables.EndEpoch, x.Variables.EndUepoch = "", ""

	start, answer, bridge, end := cdrTimes(x)
	// earliest created_time across callflows (the pre-transfer leg)
	if !start.Equal(time.UnixMicro(1766300000250000)) {
		t.Errorf("start = %v", start)
	}
	if !answer.Equal(time.UnixMicro(1766300005500000)) || !bridge.Equal(time.UnixMicro(1766300005600000)) {
		t.Errorf("answer/bridge = %v/%v", answer, bridge)
	}
	if !end.Equal(time.UnixMicro(1766300065750000)) {
		t.Errorf("end = %v", end)
	}
}

func TestHandleXMLCDRUnknownDomainIsNotTenantOne(t *testing.T) {
	h := newCDRTestHandler(t)
	h.DB.Create(&models.Tenant{Name: "Default", Domain: "default.example.com"})

	// encode=false: raw XML body
	body := strings.Replace(sampleCDR, "Acme.Example.com", "nobody.example.org", 1)
	if code := postCDR(t, h, body, "application/x-www-form-plaintext"); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var r models.CallRecord
	if err := h.DB.First(&r).Error; err != nil {
		t.Fatal(err)
	}
	if r.TenantID != 0 {
		t.Errorf("tenant = %d, want 0 (unattributed)", r.TenantID)
	}
}

func TestHandleXMLCDRTenantIDVariableWins(t *testing.T) {
	h := newCDRTestHandler(t)
	h.DB.Create(&models.Tenant{Name: "Default", Domain: "default.example.com"})
	acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
	h.DB.Create(&acme)
	other := models.Tenant{Name: "Other", Domain: "other.example.com"}
	h.DB.Create(&other)

	body := strings.Replace(sampleCDR, "<user_name>", "<tenant_id>"+strconv.FormatUint(uint64(other.ID), 10)+"</tenant_id>\n    <user_name>", 1)
	if code := postCDR(t, h, "cdr="+url.QueryEscape(body), "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var r models.CallRecord
	h.DB.First(&r)
	if r.TenantID != other.ID {
		t.Errorf("tenant = %d, want %d", r.TenantID, other.ID)
	}
}

func TestXMLCDRConfig(t *testing.T) {
	t.Setenv("FREESWITCH_XML_CURL_URL", "http://10.0.0.5:9090/api/freeswitch/")
	h := &FSHandler{Config: &config.Config{FreeSwitchAPIKey: "k3y&with<specials>", ServerPort: "8080"}}
	out := h.buildXMLCDRConfig()

	var doc struct {
		Section struct {
			Name   string `xml:"name,attr"`
			Config struct {
				Name   string `xml:"name,attr"`
				Params []struct {
					Name  string `xml:"name,attr"`
					Value string `xml:"value,attr"`
				} `xml:"settings>param"`
			} `xml:"configuration"`
		} `xml:"section"`
	}
	if err := xml.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatalf("xml_cdr.conf does not parse: %v\n%s", err, out)
	}
	if doc.Section.Name != "configuration" || doc.Section.Config.Name != "xml_cdr.conf" {
		t.Fatalf("wrong section/config: %+v", doc.Section)
	}
	params := map[string]string{}
	for _, p := range doc.Section.Config.Params {
		params[p.Name] = p.Value
	}
	for name, want := range map[string]string{
		"url":         "http://10.0.0.5:9090/api/freeswitch/cdr",
		"cred":        "freeswitch:k3y&with<specials>",
		"auth-scheme": "basic",
		"encode":      "true",
		"err-log-dir": xmlCDRErrLogDir,
		"log-b-leg":   "false",
	} {
		if params[name] != want {
			t.Errorf("param %s = %q, want %q", name, params[name], want)
		}
	}
	if params["retries"] == "" || params["retries"] == "0" {
		t.Errorf("retries not set: %q", params["retries"])
	}

	// Without the env var it targets the local API port, like the entrypoint default
	t.Setenv("FREESWITCH_XML_CURL_URL", "")
	h.Config.ServerPort = "8181"
	if got := h.freeswitchAPIBaseURL(); got != "http://127.0.0.1:8181/api/freeswitch" {
		t.Errorf("default base URL = %q", got)
	}
}

// withoutLines drops the CDR lines that contain any of the words.
func withoutLines(cdr string, words ...string) string {
	var out []string
	for _, line := range strings.Split(cdr, "\n") {
		drop := false
		for _, w := range words {
			if strings.Contains(line, w) {
				drop = true
			}
		}
		if !drop {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func TestCDRCompletesCallRecordings(t *testing.T) {
	const callUUID = "3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e90"

	cases := []struct {
		name     string
		cdr      string
		notes    string
		wantKept bool
	}{
		{"answered and bridged", sampleCDR, "auto", true},
		{"never answered", withoutLines(sampleCDR, "answer", "bridge", "billsec"), "auto", false},
		// Answered (voicemail, IVR) but never bridged: an automatic
		// recording waits for the bridge, so it has no audio.
		{"answered, not bridged (auto)", withoutLines(sampleCDR, "bridge"), "auto", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newCDRTestHandler(t)
			if err := h.DB.AutoMigrate(&models.CallRecording{}); err != nil {
				t.Fatal(err)
			}
			acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
			h.DB.Create(&acme)
			rec := models.CallRecording{
				TenantID: acme.ID, CallUUID: callUUID, Notes: c.notes,
				FilePath:  "/var/lib/freeswitch/recordings/acme.example.com/2025/12/21/" + callUUID + ".wav",
				StartTime: time.Unix(1766300000, 0),
			}
			h.DB.Create(&rec)
			// A recording of another call is left alone.
			other := models.CallRecording{TenantID: acme.ID, CallUUID: "other-call", Notes: "auto"}
			h.DB.Create(&other)

			if code := postCDR(t, h, "cdr="+url.QueryEscape(c.cdr), "application/x-www-form-urlencoded"); code != http.StatusOK {
				t.Fatalf("status = %d", code)
			}

			var got models.CallRecording
			err := h.DB.Unscoped().Where("call_uuid = ?", callUUID).First(&got).Error
			if !c.wantKept {
				if err == nil {
					t.Fatalf("recording should be deleted, still there: %+v", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("recording gone: %v", err)
			}
			var cdr models.CallRecord
			h.DB.First(&cdr)
			if got.CallRecordID != cdr.ID || cdr.ID == 0 {
				t.Errorf("call_record_id = %d, want %d", got.CallRecordID, cdr.ID)
			}
			if got.Duration != 60 {
				t.Errorf("duration = %d, want billsec 60", got.Duration)
			}
			if want := time.UnixMicro(1766300065750000); !got.EndTime.Equal(want) {
				t.Errorf("end = %v, want %v", got.EndTime, want)
			}

			var untouched models.CallRecording
			h.DB.First(&untouched, other.ID)
			if untouched.CallRecordID != 0 || !untouched.EndTime.IsZero() {
				t.Errorf("other call's recording changed: %+v", untouched)
			}
		})
	}
}

// A + survives both the form decoding and the variable decoding, and the
// direction is the PBX's (FreeSWITCH says "inbound" for every call a
// phone places).
func TestCDRKeepsPlusAndPBXDirection(t *testing.T) {
	h := newCDRTestHandler(t)
	h.DB.Create(&models.Tenant{Name: "Acme", Domain: "acme.example.com"})
	outside := strings.Replace(sampleCDR, "<destination_number>1002</destination_number>\n    <hangup_cause>",
		"<sip_gateway_name>carrier</sip_gateway_name>\n    <hangup_cause>", 1)
	outside = strings.Replace(outside, "<uuid>3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e90</uuid>", "<uuid>3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e91</uuid>", 1)
	// The dialled number is in the first callflow's caller profile, which
	// FreeSWITCH doesn't URL-encode.
	outside = strings.Replace(outside, "<destination_number>2000</destination_number>", "<destination_number>+442071234567</destination_number>", 1)
	inbound := strings.Replace(sampleCDR, "<direction>inbound</direction>\n    <uuid>", "<direction>inbound</direction>\n    <call_direction>inbound</call_direction>\n    <uuid>", 1)
	for _, body := range []string{sampleCDR, outside, inbound} {
		if body == inbound {
			h.DB.Exec("DELETE FROM call_records")
		}
		if code := postCDR(t, h, "cdr="+url.QueryEscape(body), "application/x-www-form-urlencoded"); code != http.StatusOK {
			t.Fatalf("status = %d", code)
		}
		var r models.CallRecord
		h.DB.Order("id desc").First(&r)
		switch body {
		case sampleCDR:
			if r.Direction != models.CallDirectionLocal || r.CallerIDName != "Alice & Bob" {
				t.Errorf("1001 to 1002: %s %q", r.Direction, r.CallerIDName)
			}
			h.DB.Exec("DELETE FROM call_records")
		case outside:
			if r.Direction != models.CallDirectionOutbound || r.DestinationNumber != "+442071234567" {
				t.Errorf("to a gateway: %s %q", r.Direction, r.DestinationNumber)
			}
		case inbound:
			if r.Direction != models.CallDirectionInbound {
				t.Errorf("call_direction=inbound: %s", r.Direction)
			}
		}
	}
}

// A phone signed in as d_<mac> is recorded as the extension it calls as.
func TestCDRDeviceCallsAsItsExtension(t *testing.T) {
	h := newCDRTestHandler(t)
	h.DB.Create(&models.Tenant{Name: "Acme", Domain: "acme.example.com"})
	body := strings.NewReplacer(
		"<caller_id_name>Alice%20%26%20Bob</caller_id_name>", "<caller_id_name>d_00156500d001</caller_id_name>",
		"<caller_id_number>1001</caller_id_number>\n", "<caller_id_number>d_00156500d001</caller_id_number>\n    <linked_extension>1003</linked_extension>\n    <effective_caller_id_number>1003</effective_caller_id_number>\n    <effective_caller_id_name>Carol</effective_caller_id_name>\n",
	).Replace(sampleCDR)
	if !strings.Contains(body, "linked_extension") {
		t.Fatal("sample changed; fix the test")
	}
	if code := postCDR(t, h, "cdr="+url.QueryEscape(body), "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var r models.CallRecord
	h.DB.Order("id desc").First(&r)
	if r.CallerIDNumber != "1003" || r.CallerIDName != "Carol" {
		t.Errorf("recorded as %q %q, want 1003 Carol", r.CallerIDNumber, r.CallerIDName)
	}
}

// A recording completed by its CDR is queued for automatic transcription
// when the tenant transcribes every recording, and not otherwise.
func TestCDRQueuesRecordingTranscript(t *testing.T) {
	const callUUID = "3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e90"
	for _, automatic := range []bool{false, true} {
		t.Run(map[bool]string{false: "on demand", true: "automatic"}[automatic], func(t *testing.T) {
			h := newCDRTestHandler(t)
			if err := h.DB.AutoMigrate(&models.CallRecording{}, &models.ModuleState{}, &models.SettingValue{},
				&models.TenantProfile{}, &models.SpeechProfile{}, &models.AIJob{}, &models.Extension{}); err != nil {
				t.Fatal(err)
			}
			acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
			h.DB.Create(&acme)
			on := true
			models.SetTenantModule(h.DB, acme.ID, models.ModuleTranscription, &on)
			h.DB.Create(&models.SpeechProfile{Name: "S", Format: models.SpeechFormatOpenAI, APIKeyEncrypted: models.SealSecret("k"),
				IsDefault: true, Enabled: true})
			if automatic {
				models.SetSettingValue(h.DB, models.SettingScopeTenant, acme.ID, models.ModuleTranscription,
					models.SetTRRecordingMode, models.SettingSet{Value: []byte(`"automatic"`)})
			}
			rec := models.CallRecording{TenantID: acme.ID, CallUUID: callUUID, Notes: "auto", Channels: 2,
				FilePath: "/var/lib/freeswitch/recordings/acme.example.com/" + callUUID + ".wav", StartTime: time.Unix(1766300000, 0)}
			h.DB.Create(&rec)
			if code := postCDR(t, h, "cdr="+url.QueryEscape(sampleCDR), "application/x-www-form-urlencoded"); code != http.StatusOK {
				t.Fatalf("status = %d", code)
			}
			var jobs []models.AIJob
			h.DB.Find(&jobs)
			if automatic != (len(jobs) == 1) {
				t.Fatalf("jobs %+v", jobs)
			}
			if automatic && (jobs[0].SourceType != models.AISourceRecording || jobs[0].SourceID != rec.ID ||
				jobs[0].Trigger != models.AITriggerAutomatic || jobs[0].State != models.AIJobQueued) {
				t.Errorf("job %+v", jobs[0])
			}
		})
	}
}

// FreeSWITCH writes "nan" for a call with no audio; it must not be stored,
// since no JSON reply can carry NaN.
func TestParseMOS(t *testing.T) {
	for in, want := range map[string]float64{"4.371": 4.37, "1": 1, "5": 5, "nan": 0, "NaN": 0, "-nan": 0, "inf": 0, "0.5": 0, "": 0, "x": 0} {
		if got := parseMOS(in); got != want {
			t.Errorf("parseMOS(%q) = %v, want %v", in, got, want)
		}
	}
}

// A browser or app client signs in under its own SIP name; its calls belong
// to the extension it's linked to.
func TestHandleXMLCDRLinkedExtension(t *testing.T) {
	h := newCDRTestHandler(t)
	if err := h.DB.AutoMigrate(&models.Extension{}); err != nil {
		t.Fatal(err)
	}
	acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
	h.DB.Create(&acme)
	ext := models.Extension{TenantID: acme.ID, Extension: "1001", Enabled: true}
	h.DB.Create(&ext)

	xml := strings.Replace(sampleCDR, "<rtp_audio_in_mos>", "<user_name>web_1001_ab12</user_name><linked_extension>1001</linked_extension><rtp_audio_in_mos>", 1)
	if code := postCDR(t, h, "cdr="+url.QueryEscape(xml), "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var r models.CallRecord
	h.DB.First(&r)
	if r.Extension != "1001" || r.ExtensionID != ext.ID {
		t.Fatalf("extension = %q (id %d), want 1001 (id %d)", r.Extension, r.ExtensionID, ext.ID)
	}
}

// The record of a call to an emergency number raises the alert, even when
// no route could carry the call.
func TestCDRReportsEmergencyCalls(t *testing.T) {
	for dest, want := range map[string]bool{"911": true, "1002": false} {
		h := newCDRTestHandler(t)
		if err := h.DB.AutoMigrate(models.NumberModels()...); err != nil {
			t.Fatal(err)
		}
		h.DB.Create(&models.Tenant{Name: "Acme", Domain: "acme.example.com"})
		got := make(chan string, 1)
		h.OnEmergency = func(r *models.CallRecord) { got <- r.DestinationNumber }
		body := strings.Replace(sampleCDR, "<destination_number>1002</destination_number>\n    <hangup_cause>", "<destination_number>"+dest+"</destination_number>\n    <hangup_cause>", 1)
		if code := postCDR(t, h, "cdr="+url.QueryEscape(body), "application/x-www-form-urlencoded"); code != http.StatusOK {
			t.Fatalf("status = %d", code)
		}
		select {
		case n := <-got:
			if !want || n != dest {
				t.Errorf("a call to %s was reported as %s", dest, n)
			}
		case <-time.After(300 * time.Millisecond):
			if want {
				t.Errorf("a call to %s wasn't reported", dest)
			}
		}
	}
}

// Recordings made during a call get its call record and keep the length they
// have; one whose end hasn't come is closed with the call. A dialplan
// recording of the same call is still kept.
func TestCDRLinksRecordingsOnDemand(t *testing.T) {
	const callUUID = "3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e90"
	defer func(d time.Duration) { recordingEndGrace = d }(recordingEndGrace)
	recordingEndGrace = 10 * time.Millisecond
	h := newCDRTestHandler(t)
	if err := h.DB.AutoMigrate(&models.CallRecording{}, &models.Extension{}); err != nil {
		t.Fatal(err)
	}
	acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
	h.DB.Create(&acme)
	done := models.CallRecording{TenantID: acme.ID, CallUUID: callUUID, LegUUID: "b", Trigger: models.RecordingOnDemand, Duration: 7, FilePath: "/r/1.wav", StartTime: time.Now().Add(-30 * time.Second)}
	going := models.CallRecording{TenantID: acme.ID, CallUUID: "agent", LegUUID: callUUID, Trigger: models.RecordingOnDemand, InProgress: true, FilePath: "/r/2.wav", StartTime: time.Now().Add(-9 * time.Second)}
	h.DB.Create(&done)
	h.DB.Create(&going)
	xml := strings.Replace(sampleCDR, "<rtp_audio_in_mos>", "<record_path>/var/lib/freeswitch/recordings/acme.example.com/x.wav</record_path><rtp_audio_in_mos>", 1)
	if code := postCDR(t, h, "cdr="+url.QueryEscape(xml), "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	time.Sleep(200 * time.Millisecond)
	var recs []models.CallRecording
	h.DB.Order("id").Find(&recs)
	if len(recs) != 3 {
		t.Fatalf("%d recordings, want the two and the dialplan's", len(recs))
	}
	if recs[0].CallRecordID == 0 || recs[0].Duration != 7 {
		t.Errorf("finished one: %+v", recs[0])
	}
	if recs[1].CallRecordID == 0 || recs[1].InProgress || recs[1].Duration != 9 {
		t.Errorf("unfinished one: %+v", recs[1])
	}
	if recs[2].Trigger != models.RecordingAutomatic {
		t.Errorf("dialplan's: %+v", recs[2])
	}
}

// Who picked the call up, whether they were rung as their extension, on a
// phone with its own sign-in, or as a queue's agent.
func TestCDRAnsweredBy(t *testing.T) {
	for name, tc := range map[string]struct{ vars, want string }{
		"extension":         {"<dialed_user>1002</dialed_user>", "1002"},
		"app":               {"<dialed_user>app_1002_x</dialed_user>", "1002"},
		"outside number":    {"<dialed_user>nobody</dialed_user>", ""},
		"queue":             {"<cc_agent>1002%40acme.example.com</cc_agent><cc_queue_answered_epoch>1700000000</cc_queue_answered_epoch>", "1002"},
		"queue, unanswered": {"<cc_agent>1002%40acme.example.com</cc_agent>", ""},
	} {
		t.Run(name, func(t *testing.T) {
			h := newCDRTestHandler(t)
			if err := h.DB.AutoMigrate(&models.Extension{}, &models.Device{}, &models.DeviceLine{}, &models.ClientRegistration{}); err != nil {
				t.Fatal(err)
			}
			acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
			h.DB.Create(&acme)
			ext := models.Extension{TenantID: acme.ID, Extension: "1002", Enabled: true}
			h.DB.Create(&ext)
			h.DB.Create(&models.ClientRegistration{TenantID: acme.ID, ExtensionID: &ext.ID, RegistrationUser: "app_1002_x", EndpointType: models.EndpointTypeDevice, Enabled: true})
			xml := strings.Replace(sampleCDR, "<rtp_audio_in_mos>", tc.vars+"<rtp_audio_in_mos>", 1)
			if code := postCDR(t, h, "cdr="+url.QueryEscape(xml), "application/x-www-form-urlencoded"); code != http.StatusOK {
				t.Fatalf("status = %d", code)
			}
			var r models.CallRecord
			h.DB.First(&r)
			if r.BridgeTime == nil || r.AnsweredBy != tc.want {
				t.Fatalf("answered by %q, want %q (picked up: %v)", r.AnsweredBy, tc.want, r.BridgeTime)
			}
		})
	}
}

// A call placed on request belongs to the extension that asked for it.
func TestCDRCallOnRequest(t *testing.T) {
	h := newCDRTestHandler(t)
	if err := h.DB.AutoMigrate(&models.Extension{}, &models.CallRequest{}); err != nil {
		t.Fatal(err)
	}
	acme := models.Tenant{Name: "Acme", Domain: "acme.example.com"}
	h.DB.Create(&acme)
	x, err := parseXMLCDR(sampleCDR)
	if err != nil {
		t.Fatal(err)
	}
	id := x.Variables.UUID
	h.DB.Create(&models.CallRequest{UUID: uuid.MustParse(id), TenantID: acme.ID, FromExtension: "1001"})
	xml := strings.Replace(sampleCDR, "<user_name>1001</user_name>", "<callsign_call_id>"+id+"</callsign_call_id>", 1)
	if code := postCDR(t, h, "cdr="+url.QueryEscape(xml), "application/x-www-form-urlencoded"); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	var r models.CallRecord
	if h.DB.First(&r); r.Extension != "1001" {
		t.Fatalf("extension = %q, want 1001", r.Extension)
	}
}
