package freeswitch

import (
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"github.com/google/uuid"
)

func flow(dest, context string, at time.Time) XMLCallflow {
	var f XMLCallflow
	f.CallerProfile.DestinationNumber = dest
	f.CallerProfile.Context = context
	f.Times.ProfileCreatedTime = itoa(at.UnixMicro())
	return f
}

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

func labels(steps []models.CallEvent) string {
	var out []string
	for _, s := range steps {
		out = append(out, s.Kind+": "+s.Label)
	}
	return strings.Join(out, " | ")
}

// An inbound call: number -> IVR (module) -> ring group (module), then
// a time condition only the XML dialplan saw, answered, caller hung up.
func TestCDRJourneySteps(t *testing.T) {
	t0 := time.Unix(1766300000, 0)
	bridged := t0.Add(9 * time.Second)
	end := t0.Add(70 * time.Second)
	rec := &models.CallRecord{UUID: uuid.New(), TenantID: 1, CallerIDName: "Outside", CallerIDNumber: "15551118888",
		StartTime: t0, BridgeTime: &bridged, EndTime: &end, Duration: 70, HangupCause: "NORMAL_CLEARING"}
	x := &XMLCDRData{}
	x.Variables.HangupDisposition = "recv_bye"
	// newest first, as FreeSWITCH lists them
	x.Callflow = []XMLCallflow{
		flow("1002", "pbx.test", t0.Add(4*time.Second)),
		flow("7000", "pbx.test", t0.Add(3*time.Second)),
		flow("2000", "pbx.test", t0.Add(2*time.Second)),
		flow("5000", "pbx.test", t0.Add(time.Second)),
		flow("+15557770001", "public", t0),
	}
	existing := []models.CallEvent{
		{At: t0.Add(time.Second + time.Millisecond), Kind: models.StepIVR, Label: "IVR menu Main (5000)"},
		{At: t0.Add(2*time.Second - time.Millisecond), Kind: models.StepTransfer, Label: "Sent to Ring group Sales (2000)"},
		{At: t0.Add(4*time.Second + time.Millisecond), Kind: models.StepExtension, Label: "Extension Bob (1002)"},
		{At: bridged, Kind: models.StepAnswered, Label: "Answered by Bob (1002)"},
	}
	names := map[string]string{"7000": "Time condition Hours (7000)"}
	steps := append(cdrJourneySteps(rec, x, func(n string) string { return names[n] }), existing...)
	sort.SliceStable(steps, func(i, j int) bool { return steps[i].At.Before(steps[j].At) })
	got := labels(models.MergeJourney(steps))
	want := "number: Outside (15551118888) called +15557770001 | ivr: IVR menu Main (5000) | transfer: Sent to Ring group Sales (2000) | " +
		"transfer: Sent to Time condition Hours (7000) | extension: Extension Bob (1002) | answered: Answered by Bob (1002) | hangup: Outside (15551118888) hung up"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

// An extension's call out through the XML routes: translated, sent via a
// gateway, answered there (no module steps at all).
func TestCDRJourneyStepsOutbound(t *testing.T) {
	t0 := time.Unix(1766300000, 0)
	bridged := t0.Add(5 * time.Second)
	rec := &models.CallRecord{UUID: uuid.New(), TenantID: 1, CallerIDNumber: "1005", StartTime: t0,
		BridgeTime: &bridged, Duration: 30, GatewayName: "carrier", HangupCause: "NORMAL_CLEARING"}
	x := &XMLCDRData{}
	x.Variables.HangupDisposition = "send_bye"
	x.Callflow = []XMLCallflow{flow("+14155550199", "pbx.test", t0.Add(time.Millisecond)), flow("4155550199", "pbx.test", t0)}
	got := labels(models.MergeJourney(cdrJourneySteps(rec, x, func(string) string { return "" })))
	want := "call: 1005 dialled 4155550199 | route: Number translated to +14155550199 | route: Sent out via carrier | answered: Answered | hangup: The other side hung up"
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
}

func TestMentions(t *testing.T) {
	for label, want := range map[string]bool{
		"Ring group Sales (2000)": true, "Extension 12000": false, "Sent to 2000": true, "20001 rang": false,
	} {
		if models.Mentions(label, "2000") != want {
			t.Errorf("%q: want %v", label, want)
		}
	}
	if !translated("4155550199", "+14155550199") || !translated("02071234567", "+442071234567") || translated("1002", "+1002") {
		t.Error("translated")
	}
}

// A call the PBX placed itself (a fax being sent): the caller profile has
// the dialled number on both sides, so the step names the caller ID sent.
func TestCDRJourneyStepsOriginated(t *testing.T) {
	t0 := time.Unix(1766300000, 0)
	rec := &models.CallRecord{UUID: uuid.New(), TenantID: 1, CallerIDNumber: "+15555550100", StartTime: t0,
		GatewayName: "carrier", HangupCause: "NORMAL_CLEARING"}
	x := &XMLCDRData{}
	x.Variables.OriginationCallerIDNumber = "%2B15555550100"
	f := flow("+15555550200", "default", t0)
	f.CallerProfile.CallerIDNumber = "+15555550200"
	x.Callflow = []XMLCallflow{f}
	got := labels(cdrJourneySteps(rec, x, func(string) string { return "" }))
	if !strings.HasPrefix(got, "call: Called +15555550200 as +15555550100") {
		t.Errorf("got %s", got)
	}
}
