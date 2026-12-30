package callcontrol

import (
	"bufio"
	"fmt"
	"math/rand"
	"net"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/esl/route"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fakeMailbox stands in for the voicemail module and notes who a call is for.
type fakeMailbox struct {
	*esl.BaseService
	got func(string)
}

func (f *fakeMailbox) Handle(*esl.Call, *eventsocket.Event) {}
func (f *fakeMailbox) Deposit(_ *esl.Call, vc esl.VoicemailCall) {
	if vc.Greeting != "" {
		f.got("GREETING " + vc.Greeting)
	}
	f.got("VOICEMAIL " + vc.Mailbox)
}
func (f *fakeMailbox) Check(*esl.Call, esl.VoicemailCall) {}

// bench is a tenant with extensions 1001 to 1005, and a stand-in for
// FreeSWITCH that notes what a call is told to do.
type bench struct {
	t     *testing.T
	db    *gorm.DB
	svc   *Service
	ln    net.Listener
	addr  string
	run   chan func(*eventsocket.Connection)
	calls int

	mu   sync.Mutex
	apps []string
}

func newBench(t *testing.T) *bench {
	t.Helper()
	log.SetLevel(log.ErrorLevel)
	db, err := gorm.Open(sqlite.Open("file:"+strings.ReplaceAll(t.Name(), "/", "_")+"?mode=memory&cache=private"),
		&gorm.Config{Logger: logger.Discard, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	if c, err := db.DB(); err == nil {
		c.SetMaxOpenConns(1)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.Extension{}, &models.ExtensionProfile{}, &models.CallHandlingRule{}, &models.HolidayList{}, &models.CallRecording{},
		&models.CallEvent{}, &models.DefaultOutboundRoute{}, &models.Gateway{}, &models.RoutingGrant{}, &models.CallBlock{},
		&models.Device{}, &models.DeviceLine{}, &models.ClientRegistration{}, &models.ClassOfService{}, &models.Location{},
		&models.TimeCondition{}, &models.FeatureCode{}, &models.EmergencyRoute{},
		&models.Contact{}, &models.PersonalContact{}, &models.MediaFile{}, &models.GreetingScript{}, &models.User{}); err != nil {
		t.Fatal(err)
	}
	b := &bench{t: t, db: db, run: make(chan func(*eventsocket.Connection), 1)}
	b.must(db.Create(&models.Tenant{Name: "A", Domain: "a.test", Enabled: true, Settings: `{"country":"GB","timezone":"UTC"}`}).Error)
	b.must(db.Create(&models.Gateway{GatewayName: "one", Enabled: true}).Error)
	b.must(db.Create(&models.DefaultOutboundRoute{Name: "world", DigitPrefix: "+", DigitMin: 7, DigitMax: 15, GatewayID: 1, Enabled: true}).Error)
	for i := 1; i <= 5; i++ {
		b.must(db.Create(&models.Extension{TenantID: 1, Extension: fmt.Sprintf("100%d", i), Enabled: true, VoicemailEnabled: true}).Error)
	}
	// 1004 forwards on to 1005.
	b.must(db.Model(&models.Extension{}).Where("extension = ?", "1004").
		Updates(map[string]any{"forward_all_enabled": true, "forward_all_destination": "1005"}).Error)
	ext := uint(1)
	b.must(db.Create(&models.ClientRegistration{TenantID: 1, ExtensionID: &ext, RegistrationUser: "web_1001_x"}).Error)

	m := esl.NewManager(nil, db)
	b.must(m.Modules.Register(&fakeMailbox{esl.NewBaseService(route.Voicemail), b.note}))
	b.svc = New()
	b.must(b.svc.Init(m))

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	b.must(err)
	b.addr = ln.Addr().String()
	ln.Close()
	go eventsocket.ListenAndServe(b.addr, func(conn *eventsocket.Connection) { (<-b.run)(conn) })
	return b
}

func (b *bench) must(err error) {
	b.t.Helper()
	if err != nil {
		b.t.Fatal(err)
	}
}

func (b *bench) note(s string) { b.mu.Lock(); b.apps = append(b.apps, s); b.mu.Unlock() }

// call sends one call to extension 1001 through handle. results are how each
// ring attempt ends, in turn. It returns what FreeSWITCH was told to do.
func (b *bench) call(uuid, from string, sentOn bool, results []string, handle func(*callContext)) []string {
	b.t.Helper()
	b.mu.Lock()
	b.apps = nil
	b.mu.Unlock()
	handled := make(chan struct{})
	b.run <- func(conn *eventsocket.Connection) {
		c := esl.NewCall(conn, &eventsocket.Event{Header: eventsocket.EventHeader{}})
		handle(&callContext{conn: c, manager: b.svc.Manager(), db: b.db, uuid: uuid, callerID: from, callerName: "Caller",
			dest: "1001", domain: "a.test", tenantID: 1, userName: from, defaultForward: sentOn,
			logger: log.WithField("uuid", uuid)})
		c.Close()
		close(handled)
	}
	var c net.Conn
	var err error
	for i := 0; i < 200; i++ {
		if c, err = net.Dial("tcp", b.addr); err == nil {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	b.must(err)
	defer c.Close()
	c.SetDeadline(time.Now().Add(20 * time.Second))
	event := func(lines ...string) {
		body := strings.Join(lines, "\n") + "\n\n"
		fmt.Fprintf(c, "Content-Length: %d\nContent-Type: text/event-plain\n\n%s", len(body), body)
	}
	r := bufio.NewReader(c)
	for {
		hdr := map[string]string{}
		first := ""
		for {
			l, err := r.ReadString('\n')
			if err != nil {
				b.t.Fatalf("%s: the call's socket: %v", uuid, err)
			}
			if l = strings.TrimRight(l, "\r\n"); l == "" {
				if first == "" {
					continue
				}
				break
			}
			if first == "" {
				first = l
			}
			k, v, _ := strings.Cut(l, ": ")
			hdr[strings.ToLower(k)] = v
		}
		fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK\n\n")
		if first == "exit" {
			break
		}
		if first != "sendmsg" {
			continue
		}
		app := hdr["execute-app-name"]
		b.note(strings.TrimSpace(app + " " + hdr["execute-app-arg"]))
		done := []string{"Event-Name: CHANNEL_EXECUTE_COMPLETE", "Application-UUID: " + hdr["event-uuid"]}
		if app == "bridge" {
			res := "NO_ANSWER"
			if len(results) > 0 {
				res, results = results[0], results[1:]
			}
			if res == "ORIGINATOR_CANCEL" {
				event("Event-Name: CHANNEL_HANGUP")
			}
			done = append(done, "variable_originate_disposition: "+res)
		}
		if hdr["event-uuid"] != "" {
			event(done...)
		}
	}
	<-handled
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.apps...)
}

// journeys returns the steps logged for each call, once they have all landed
// (they are saved in the background).
func (b *bench) journeys() map[string][]string {
	last := int64(-1)
	for {
		var n int64
		b.db.Model(&models.CallEvent{}).Count(&n)
		if n == last {
			break
		}
		last = n
		time.Sleep(150 * time.Millisecond)
	}
	var steps []models.CallEvent
	b.must(b.db.Order("seq").Find(&steps).Error)
	out := map[string][]string{}
	for _, s := range steps {
		out[s.CallUUID] = append(out[s.CallUUID], s.Kind+" | "+s.Label+" | "+s.Detail)
	}
	return out
}

func pick[T any](r *rand.Rand, of ...T) T { return of[r.Intn(len(of))] }

// mix sets extension 1001, its profile and its tenant up at random, and
// says how.
func (b *bench) mix(r *rand.Rand) string {
	const outside, barred = "+447700900123", "+33142685300"
	targets := []string{"1002", "1004", outside, barred, "2000", ""}
	var said []string
	say := func(f string, a ...any) { said = append(said, fmt.Sprintf(f, a...)) }

	b.must(b.db.Exec("DELETE FROM call_handling_rules").Error)
	b.must(b.db.Exec("DELETE FROM setting_values").Error)
	b.must(b.db.Exec("DELETE FROM extension_profiles").Error)
	b.must(b.db.Exec("DELETE FROM module_states").Error)

	prof := uint(1)
	e := models.Extension{}
	b.must(b.db.First(&e, 1).Error)
	e.ProfileID, e.CallTimeout = nil, nil
	if r.Intn(4) > 0 {
		e.ProfileID = &prof
		p := models.ExtensionProfile{ID: prof, TenantID: 1, Name: "P"}
		if r.Intn(3) > 0 { // or it leaves calls to the extension
			class := models.ClassOfService{TenantID: 1, Key: "national", Name: "National", TollAllow: models.TollNoInternational}
			b.must(b.db.Where("tenant_id = 1 AND key = 'national'").FirstOrCreate(&class).Error)
			p.ClassOfServiceID = &class.ID
		}
		if r.Intn(4) == 0 {
			no := false
			p.Permissions.ForwardOutside = &no
			say("profile: no forwarding outside")
		}
		if r.Intn(3) == 0 {
			rt := 18
			p.CallHandling.RingTimeout = &rt
		}
		b.must(b.db.Create(&p).Error)
	}
	if r.Intn(3) == 0 {
		rt := 33
		e.CallTimeout = &rt
	}
	e.TollAllow = pick(r, "", "local,domestic", "none")
	e.VoicemailEnabled = r.Intn(4) > 0
	e.DoNotDisturb = r.Intn(6) == 0
	e.RecordInbound = nil
	if r.Intn(8) == 0 {
		yes := true
		e.RecordInbound = &yes
	}
	e.ForwardAllEnabled, e.ForwardAllDestination = r.Intn(4) == 0, pick(r, targets...)
	e.FollowMeEnabled = r.Intn(3) == 0
	e.FollowMeDestinations, e.FollowMeDestination = nil, ""
	switch r.Intn(5) {
	case 0:
		e.SetFollowMe(models.FollowMeTargets{{Number: barred, Timeout: 20}})
	case 1:
		e.SetFollowMe(models.FollowMeTargets{{Number: "1002", Delay: 10, Timeout: 20}, {Number: outside, Delay: 5, Timeout: 40}, {Number: "1001"}})
	case 2:
		e.FollowMeDestination = "1003"
	case 3:
		no := false
		e.SetFollowMe(models.FollowMeTargets{{Number: outside, Timeout: 25, Confirm: &no}, {Number: "2000", Timeout: 25}})
	}
	for _, ev := range []models.RuleEvent{models.RuleOnPhone, models.RuleNoAnswer, models.RuleUnavailable} {
		e.SetForward(ev, nil)
		if r.Intn(2) == 0 {
			to := pick(r, targets...)
			e.SetForward(ev, &to)
			say("own %s=%q", ev, to)
		}
	}
	e.NoAnswerAction, e.NoAnswerForwardTo = pick(r, "voicemail", "voicemail", "hangup", "forward", "queue"), pick(r, targets...)
	b.must(b.db.Save(&e).Error)
	say("dnd=%v vm=%v all=%v/%q follow=%v/%v noans=%s/%q toll=%q", e.DoNotDisturb, e.VoicemailEnabled, e.ForwardAllEnabled, e.ForwardAllDestination,
		e.FollowMeEnabled, e.FollowMeList(), e.NoAnswerAction, e.NoAnswerForwardTo, e.TollAllow)

	if r.Intn(8) == 0 {
		b.must(b.db.Create(&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: 1, Module: models.ModuleVoicemail, Enabled: false}).Error)
		say("voicemail module off")
	}
	for _, key := range []string{models.SetCHForwardBusy, models.SetCHForwardNoAnswer, models.SetCHForwardOffline} {
		if to := pick(r, append(targets, "1005", "1001")...); r.Intn(2) == 0 && to != "" {
			b.must(models.SetSettingValue(b.db, models.SettingScopeTenant, 1, models.SettingsCallHandling, key,
				models.SettingSet{Value: []byte(strconv.Quote(to))}))
			say("tenant %s=%q", key, to)
		}
	}
	extID := uint(1)
	for i := r.Intn(5); i > 0; i-- {
		x := models.CallHandlingRule{TenantID: 1, Name: fmt.Sprintf("r%d", i), Priority: r.Intn(3) * 10, Enabled: true,
			Events:       models.CallHandlingEvents{AnyCall: r.Intn(3) == 0, OnPhone: r.Intn(2) == 0, NoAnswer: r.Intn(2) == 0, Unavailable: r.Intn(2) == 0},
			ActionType:   pick(r, models.RuleActionForward, models.RuleActionVoicemail, models.RuleActionFindMe, models.RuleActionReject, models.RuleActionRingDevices, "", "nonsense"),
			ActionTarget: pick(r, targets...)}
		if x.ActionType == models.RuleActionVoicemail {
			x.ActionTarget = pick(r, "", "1001", "1003")
		}
		x.ActionParams.RingTimeout = pick(r, 0, 12)
		x.ActionParams.RejectReason = pick(r, "", "busy", "declined", "unavailable")
		x.ActionParams.FindMeMode = pick(r, "", "simultaneous", "sequential")
		x.ActionParams.FindMeDelay = pick(r, 0, 7)
		x.ActionParams.FindMeNumbers = pick(r, []string{"1002", " " + outside, "2000", ""}, []string{barred}, []string{outside}, nil)
		x.ActionParams.RingDevices.DeskPhone, x.ActionParams.RingDevices.Softphone, x.ActionParams.RingDevices.Mobile = r.Intn(2) == 0, r.Intn(2) == 0, r.Intn(2) == 0
		switch r.Intn(4) {
		case 0:
			x.Conditions = models.CallHandlingConditions{{Type: "caller_id", Op: "equals", Value: "1002"}}
		case 1:
			x.Conditions = models.CallHandlingConditions{{Type: "caller_name", Op: "equals", Value: "caller"}}
		}
		whose := "own"
		if x.ExtensionID = &extID; r.Intn(2) == 0 {
			x.ExtensionID, x.ProfileID, whose = nil, &prof, "profile"
		}
		b.must(b.db.Create(&x).Error)
		say("%s rule %s@%d %+v %s→%q %+v if %v", whose, x.Name, x.Priority, x.Events, x.ActionType, x.ActionTarget, x.ActionParams, x.Conditions)
	}
	return strings.Join(said, "\n  ")
}

// lock gives extension 1001's profile, if it has one, locks at random, and
// says which.
func (b *bench) lock(r *rand.Rand) (models.CallHandlingOverride, string) {
	var p models.ExtensionProfile
	if b.db.Limit(1).Find(&p); p.ID == 0 {
		return p.CallHandling, ""
	}
	for _, ev := range models.HandlingEvents {
		if r.Intn(2) == 0 {
			p.CallHandling.Locked = append(p.CallHandling.Locked, ev)
		}
	}
	p.CallHandling.LockRingTime = r.Intn(2) == 0
	b.must(b.db.Save(&p).Error)
	return p.CallHandling, fmt.Sprintf("locked: %v, ring time %v", p.CallHandling.Locked, p.CallHandling.LockRingTime)
}

// A locked point must go exactly as if the extension had nothing of its own
// there.
func TestLockedCallHandling(t *testing.T) {
	results := []string{"USER_BUSY", "NO_ANSWER", "USER_NOT_REGISTERED", "SUCCESS"}
	for part := 0; part < 4; part++ {
		t.Run(strconv.Itoa(part), func(t *testing.T) {
			t.Parallel()
			b := newBench(t)
			differ := 0
			for i := 0; i < mixes(); i++ {
				seed := int64(part)*1_000_000 + int64(i)
				r := rand.New(rand.NewSource(seed))
				how := b.mix(r)
				ends := []string{pick(r, results...), pick(r, results...), pick(r, results...)}
				run := func(name string) string {
					b.must(b.db.Exec("DELETE FROM call_recordings").Error)
					id := name + "-" + strconv.Itoa(i)
					return strings.ReplaceAll(strings.ReplaceAll(strings.Join(b.call(id, "1002", false, ends, b.svc.handleExtensionCall), "\n  "), id, "UUID"), "][", ",")
				}
				free := run("free")
				ch, locked := b.lock(r)
				if locked == "" {
					continue
				}
				got := run("locked")

				// The same, by taking the extension's own away instead.
				var p models.ExtensionProfile
				b.must(b.db.First(&p).Error)
				p.CallHandling.Locked, p.CallHandling.LockRingTime = nil, false
				b.must(b.db.Save(&p).Error)
				var e models.Extension
				b.must(b.db.First(&e, 1).Error)
				var own []models.CallHandlingRule
				b.must(b.db.Where("extension_id = 1").Find(&own).Error)
				for k := range own {
					ev := &own[k].Events
					ev.Offline, ev.DND, ev.Unavailable = ev.Offline || ev.Unavailable, ev.DND || ev.Unavailable, false
				}
				for _, at := range ch.Locked {
					switch at {
					case models.RuleAnyCall:
						e.ForwardAllEnabled, e.FollowMeEnabled = false, false
					case models.RuleOnPhone:
						e.SetForward(models.RuleOnPhone, nil)
					case models.RuleNoAnswer:
						e.SetForward(models.RuleNoAnswer, nil)
						e.NoAnswerAction = "voicemail"
					case models.RuleOffline:
						e.SetForward(models.RuleUnavailable, nil)
					}
					for k := range own {
						ev := &own[k].Events
						switch at {
						case models.RuleAnyCall:
							ev.AnyCall = false
						case models.RuleOnPhone:
							ev.OnPhone = false
						case models.RuleNoAnswer:
							ev.NoAnswer = false
						case models.RuleOffline:
							ev.Offline = false
						case models.RuleDND:
							ev.DND = false
						}
					}
				}
				if ch.LockRingTime {
					e.CallTimeout = nil
				}
				b.must(b.db.Save(&e).Error)
				for k := range own {
					b.must(b.db.Save(&own[k]).Error)
				}
				if want := run("bare"); got != want {
					t.Fatalf("seed %d\n  %s\n  %s\nlocked:\n  %s\nwithout its own:\n  %s", seed, how, locked, got, want)
				}
				if got != free {
					differ++
				}
			}
			if differ < mixes()/10 {
				t.Errorf("the locks changed only %d calls", differ)
			}
			t.Logf("the locks changed %d calls", differ)
		})
	}
}

// mixes is how many random set-ups each part of the comparison tries.
// CALL_MIXES raises it for a longer look.
func mixes() int {
	if n, _ := strconv.Atoi(os.Getenv("CALL_MIXES")); n > 0 {
		return n
	}
	return 500
}

// Settings made before the list existed must do exactly what they did: the
// same commands to FreeSWITCH in the same order, and the same journey.
func TestCallHandlingMatchesOld(t *testing.T) {
	results := []string{"USER_BUSY", "NO_ANSWER", "ALLOTTED_TIMEOUT", "NO_USER_RESPONSE", "USER_NOT_REGISTERED", "SUBSCRIBER_ABSENT",
		"SUCCESS", "CALL_REJECTED", "ORIGINATOR_CANCEL", "NORMAL_TEMPORARY_FAILURE"}
	for part := 0; part < 4; part++ {
		t.Run(strconv.Itoa(part), func(t *testing.T) {
			t.Parallel()
			b := newBench(t)
			said := map[string]string{}
			seen := map[string]int{}
			for i := 0; i < mixes(); i++ {
				seed := int64(part)*1_000_000 + int64(i)
				r := rand.New(rand.NewSource(seed))
				how := b.mix(r)
				from := pick(r, "1002", "1003", "+447700900999")
				sentOn := r.Intn(6) == 0
				var ends []string
				for k := 0; k < 4; k++ {
					ends = append(ends, results[min(r.Intn(14), r.Intn(14))%len(results)])
				}
				how = fmt.Sprintf("seed %d, from %s, sent on %v, rings end %v\n  %s", seed, from, sentOn, ends, how)
				id := strconv.Itoa(i)
				got := map[string]string{}
				for _, v := range []struct {
					name   string
					handle func(*callContext)
				}{{"old", b.svc.oldHandleExtensionCall}, {"new", b.svc.handleExtensionCall}} {
					b.must(b.db.Exec("DELETE FROM call_recordings").Error)
					apps := b.call(v.name+"-"+id, from, sentOn, ends, v.handle)
					for _, a := range apps {
						seen[strings.Fields(a)[0]]++
					}
					got[v.name] = strings.ReplaceAll(strings.ReplaceAll(strings.Join(apps, "\n  "), v.name+"-"+id, "UUID"), "][", ",")
				}
				if got["old"] != got["new"] {
					t.Fatalf("%s\nold:\n  %s\nnew:\n  %s", how, got["old"], got["new"])
				}
				said[id] = how
			}
			js := b.journeys()
			for id, how := range said {
				if o, n := strings.Join(js["old-"+id], "\n  "), strings.Join(js["new-"+id], "\n  "); o != n || o == "" {
					t.Fatalf("%s\nold journey:\n  %s\nnew journey:\n  %s", how, o, n)
				}
			}
			for _, app := range []string{"bridge", "VOICEMAIL", "respond", "hangup", "answer"} {
				if seen[app] == 0 {
					t.Errorf("no mix used %s", app)
				}
			}
			t.Logf("%d mixes the same; commands: %v", len(said), seen)
		})
	}
}

// What a list can do that the old settings couldn't.
func TestCallHandlingSteps(t *testing.T) {
	const mobile = "+447700900123"
	on := func(ev models.RuleEvent) (e models.CallHandlingEvents) {
		switch ev {
		case models.RuleAnyCall:
			e.AnyCall = true
		case models.RuleOnPhone:
			e.OnPhone = true
		case models.RuleNoAnswer:
			e.NoAnswer = true
		case models.RuleOffline:
			e.Offline = true
		case models.RuleDND:
			e.DND = true
		}
		return e
	}
	rule := func(ev models.RuleEvent, steps ...models.HandlingStep) models.CallHandlingRule {
		return models.CallHandlingRule{Name: string(ev), Events: on(ev), ActionType: models.RuleActionSteps, Steps: steps}
	}
	ring := models.HandlingStep{Do: "ring", Timeout: 12}
	toMobile := models.HandlingStep{Do: "numbers", Numbers: models.FollowMeTargets{{Number: mobile, Timeout: 20}}}
	queue := models.HandlingStep{Do: "send", To: "2000"}
	vm := models.HandlingStep{Do: "voicemail"}
	const own = "bridge user/1001@a.test"
	const mob = "bridge [leg_timeout=20,group_confirm_key=1,group_confirm_file=ivr/ivr-to_accept_press_one.wav,confirm_timeout=5]loopback/" + mobile + "/a.test"
	const q = "bridge loopback/2000/a.test"

	for _, c := range []struct {
		name  string
		ext   map[string]any
		rules []models.CallHandlingRule
		ends  []string
		want  []string
	}{
		{"phones, then the mobile, then a queue, then voicemail", nil,
			[]models.CallHandlingRule{rule(models.RuleAnyCall, ring, toMobile, queue, vm)}, nil, []string{own, mob, q, "VOICEMAIL 1001"}},
		{"stops when someone answers", nil,
			[]models.CallHandlingRule{rule(models.RuleAnyCall, ring, toMobile, vm)}, []string{"NO_ANSWER", "SUCCESS"}, []string{own, mob}},
		{"stops when the phone declines", nil,
			[]models.CallHandlingRule{rule(models.RuleAnyCall, ring, toMobile, vm)}, []string{"CALL_REJECTED"}, []string{own}},
		{"out of steps: what is next for how it ended", nil,
			[]models.CallHandlingRule{rule(models.RuleAnyCall, ring), rule(models.RuleOnPhone, queue, vm), rule(models.RuleNoAnswer, toMobile)},
			[]string{"USER_BUSY"}, []string{own, q, "VOICEMAIL 1001"}},
		{"no answer ends with the last step", nil,
			[]models.CallHandlingRule{rule(models.RuleNoAnswer, toMobile)}, nil, []string{own, mob}},
		{"offline isn't do not disturb", nil,
			[]models.CallHandlingRule{rule(models.RuleDND, queue), rule(models.RuleOffline, toMobile)}, []string{"USER_NOT_REGISTERED"}, []string{own, mob}},
		{"do not disturb isn't offline", map[string]any{"do_not_disturb": true},
			[]models.CallHandlingRule{rule(models.RuleOffline, toMobile), rule(models.RuleDND, queue)}, nil, []string{q}},
		{"a step that can't be done is passed over", map[string]any{"toll_allow": "none"},
			[]models.CallHandlingRule{rule(models.RuleNoAnswer, toMobile, queue)}, nil, []string{own, q}},
		{"a row that reaches nobody leaves it to the next", map[string]any{"toll_allow": "none"},
			[]models.CallHandlingRule{rule(models.RuleNoAnswer, toMobile, models.HandlingStep{Do: "refuse", Reason: "busy"}), rule(models.RuleNoAnswer, queue)},
			nil, []string{own, q}},
		{"voicemail off, then a queue", map[string]any{"voicemail_enabled": false},
			[]models.CallHandlingRule{rule(models.RuleNoAnswer, vm, queue)}, nil, []string{own, q}},
		{"numbers in turn", nil,
			[]models.CallHandlingRule{rule(models.RuleNoAnswer, models.HandlingStep{Do: "numbers", InTurn: true,
				Numbers: models.FollowMeTargets{{Number: "1002", Timeout: 10}, {Number: "1003"}}}, vm)}, nil,
			[]string{own, "bridge [leg_timeout=10]user/1002@a.test|[leg_timeout=15]user/1003@a.test", "VOICEMAIL 1001"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newBench(t)
			if c.ext != nil {
				b.must(b.db.Model(&models.Extension{}).Where("id = 1").Updates(c.ext).Error)
			}
			id := uint(1)
			for i, r := range c.rules {
				r.TenantID, r.ExtensionID, r.Priority, r.Enabled = 1, &id, i+1, true
				b.must(b.db.Create(&r).Error)
			}
			var got []string
			for _, a := range b.call("u", "1002", false, c.ends, b.svc.handleExtensionCall) {
				if !strings.HasPrefix(a, "set ") && a != "answer" {
					got = append(got, a)
				}
			}
			if strings.Join(got, "\n") != strings.Join(c.want, "\n") {
				t.Errorf("got\n  %s\nwant\n  %s", strings.Join(got, "\n  "), strings.Join(c.want, "\n  "))
			}
		})
	}
}

// A voicemail step plays its greeting; one that's gone leaves the mailbox's.
func TestVoicemailGreeting(t *testing.T) {
	b := newBench(t)
	b.must(b.db.Create(&models.MediaFile{TenantID: 1, Name: "Closed", Filename: "c.wav", Path: "c.wav"}).Error)
	b.must(b.db.Create(&models.MediaFile{TenantID: 2, Name: "Theirs", Filename: "d.wav", Path: "d.wav"}).Error)
	id := uint(1)
	rule := models.CallHandlingRule{TenantID: 1, ExtensionID: &id, Name: "s", Enabled: true, ActionType: "steps", Events: models.CallHandlingEvents{AnyCall: true}}
	b.must(b.db.Create(&rule).Error)
	for ref, want := range map[string]string{"": "", "recording:1": "GREETING " + models.MediaStorageRoot + "/c.wav", "standard": "GREETING standard", "recording:2": "", "recording:9": "", "greeting:1": ""} {
		b.must(b.db.Model(&rule).Update("steps", models.HandlingSteps{{Do: "voicemail", Greeting: ref}}).Error)
		got := strings.Join(b.call("g"+ref, "1002", false, nil, b.svc.handleExtensionCall), "|")
		if !strings.Contains(got, "VOICEMAIL 1001") || (want != "" && !strings.Contains(got, want)) || strings.Contains(got, "GREETING") != (want != "") {
			t.Errorf("%q: %s", ref, got)
		}
	}
}

// "Try a call" must say what a call would do: the same rings, in the same
// order, and the same end.
func TestTryMatchesCalls(t *testing.T) {
	ends := map[models.RuleEvent]string{models.TryAnswered: "SUCCESS", models.RuleOnPhone: "USER_BUSY",
		models.RuleNoAnswer: "NO_ANSWER", models.RuleOffline: "USER_NOT_REGISTERED"}
	for part := 0; part < 4; part++ {
		t.Run(strconv.Itoa(part), func(t *testing.T) {
			t.Parallel()
			b := newBench(t)
			b.must(b.db.Create(&models.Contact{TenantID: 1, FirstName: "A", MobilePhone: "07700 900999"}).Error)
			b.must(b.db.Create(&models.PersonalContact{TenantID: 1, ExtensionID: 1, Name: "B", Phone: "1002"}).Error)
			seen := map[string]int{}
			for i := 0; i < mixes(); i++ {
				seed := int64(part)*1_000_000 + int64(i)
				r := rand.New(rand.NewSource(seed))
				how := b.mix(r)
				id := uint(1)
				for k := r.Intn(4); k > 0; k-- {
					x := models.CallHandlingRule{TenantID: 1, ExtensionID: &id, Name: "s", Priority: r.Intn(30), Enabled: true, ActionType: models.RuleActionSteps,
						Events: pick(r, models.CallHandlingEvents{AnyCall: true}, models.CallHandlingEvents{OnPhone: true, NoAnswer: true},
							models.CallHandlingEvents{Offline: true}, models.CallHandlingEvents{DND: true, NoAnswer: true})}
					for n := 1 + r.Intn(3); n > 0; n-- {
						s := pick(r, models.HandlingStep{Do: "send", To: pick(r, "1002", "1004", "2000", "+447700900123", "+33142685300")},
							models.HandlingStep{Do: "numbers", Numbers: models.FollowMeTargets{{Number: pick(r, "1003", "+33142685300")}}},
							models.HandlingStep{Do: "voicemail", To: pick(r, "", "1003")}, models.HandlingStep{Do: "refuse"})
						if x.Events.AnyCall && r.Intn(2) == 0 {
							s = pick(r, models.HandlingStep{Do: "ring"}, models.HandlingStep{Do: "ring", Devices: []string{pick(r, "softphone", "mobile")}})
						}
						x.Steps = append(x.Steps, s)
					}
					if r.Intn(4) == 0 {
						x.Conditions = models.CallHandlingConditions{pick(r, models.CallHandlingCondition{Type: "caller_id", Op: "equals", Value: "1002"},
							models.CallHandlingCondition{Type: "contact", Op: pick(r, "in", "not_in"), Value: pick(r, "any", "shared", "own")},
							models.CallHandlingCondition{Type: "availability", Op: "dnd", Value: pick(r, "own", "1002")})}
					}
					b.must(b.db.Create(&x).Error)
					how += fmt.Sprintf("\n  steps@%d %+v %s if %v", x.Priority, x.Events, x.Steps.Summary(), x.Conditions)
				}
				if _, locked := b.lock(r); locked != "" {
					how += "\n  " + locked
				}
				from := pick(r, "1002", "1003", "+447700900999")
				goes := pick(r, models.TryAnswered, models.RuleOnPhone, models.RuleNoAnswer, models.RuleOffline)
				var ext models.Extension
				b.must(b.db.First(&ext, 1).Error)
				own := ""
				if from[0] != '+' {
					own = from
				}
				var want, results []string
				for _, st := range models.TryCall(b.db, &ext, models.RuleCall{CallerNumber: from, CallerName: "Caller", At: models.SwitchNow()}, own, goes) {
					for _, row := range st.Rows {
						for _, s := range row.Tried {
							if !s.Did {
								continue
							}
							switch s.Do {
							case models.StepDoRing:
								want, results = append(want, "ring"), append(results, ends[goes])
							case models.StepDoNumbers, models.StepDoSend:
								want, results = append(want, "bridge"), append(results, "NO_ANSWER")
							case models.StepDoVoicemail:
								want = append(want, "VOICEMAIL "+map[bool]string{true: "1001", false: s.To}[s.To == ""])
							case models.StepDoRefuse:
								want = append(want, "respond")
							case models.StepDoEnd:
								want = append(want, "hangup")
							}
						}
					}
				}
				var got []string
				n := 0
				for _, a := range b.call(strconv.Itoa(i), from, false, results, b.svc.handleExtensionCall) {
					app, _, _ := strings.Cut(a, " ")
					switch app {
					case "bridge":
						if n < len(results) && len(got) < len(want) && want[len(got)] == "ring" && strings.Contains(a, "1001") {
							app = "ring"
						}
						n++
						got = append(got, app)
					case "VOICEMAIL":
						got = append(got, a)
					case "respond", "hangup":
						got = append(got, app)
					}
				}
				if strings.Join(got, ", ") != strings.Join(want, ", ") {
					t.Fatalf("seed %d, from %s, goes %s\n  %s\ntry said: %v\nthe call: %v", seed, from, goes, how, want, got)
				}
				for _, w := range got {
					seen[strings.Fields(w)[0]]++
				}
			}
			for _, app := range []string{"ring", "bridge", "VOICEMAIL", "respond", "hangup"} {
				if seen[app] == 0 {
					t.Errorf("no mix used %s", app)
				}
			}
			t.Logf("%v", seen)
		})
	}
}
