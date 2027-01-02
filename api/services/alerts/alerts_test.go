package alerts

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"callsign/models"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
)

type bench struct {
	*Watcher
	db     *gorm.DB
	at     time.Time
	sent   []string
	reply  map[string]string // the switch's, by the command's end
	mailOK bool
}

func benchFor(t *testing.T) *bench {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.Tenant{}, &models.User{}, &models.Extension{}, &models.Queue{}, &models.QueueAgent{}, &models.QueueSkill{}, &models.QueueSkillAgent{}, &models.QueueVisit{}, &models.Gateway{}, &models.RoutingGrant{}, &models.BannedIP{}, &models.Alert{}); err != nil {
		t.Fatal(err)
	}
	db.Create(&models.Tenant{Name: "Harbour", Domain: "h.test", Enabled: true})
	one := uint(1)
	db.Create(&models.User{TenantID: &one, Username: "a", Email: "a@h.test", Role: models.RoleTenantAdmin, Enabled: true})
	b := &bench{db: db, at: time.Date(2027, 1, 5, 15, 0, 0, 0, time.UTC), reply: map[string]string{}, mailOK: true}
	mail := func(to, subject, body string) error {
		if !b.mailOK {
			return errors.New("refused")
		}
		b.sent = append(b.sent, to+" | "+subject+" | "+body)
		return nil
	}
	b.Watcher = &Watcher{DB: db, now: func() time.Time { return b.at }, URL: "https://x.test",
		API: func(cmd string) (string, error) {
			for end, out := range b.reply {
				if strings.Contains(cmd, end) {
					return out, nil
				}
			}
			return "", errors.New("not connected")
		},
		Email:  func(_ uint, to, subject, body string) error { return mail(to, subject, body) },
		System: mail,
		Admins: func() ([]string, error) { return []string{"root@x.test"}, nil }}
	return b
}

// pass looks every 15 seconds for d, and returns the emails sent.
func (b *bench) pass(d time.Duration) []string {
	b.sent = nil
	for end := b.at.Add(d); b.at.Before(end); b.at = b.at.Add(Every) {
		b.Look()
	}
	return b.sent
}

func want(t *testing.T, what string, got []string, parts ...string) {
	t.Helper()
	if len(got) != len(parts) {
		t.Fatalf("%s: %d emails, want %d: %q", what, len(got), len(parts), got)
	}
	for i, p := range parts {
		for _, s := range strings.Split(p, "…") {
			if !strings.Contains(got[i], s) {
				t.Errorf("%s: %q isn't in %q", what, s, got[i])
			}
		}
	}
}

func status(state, status string) string { return "State\t" + state + "\nStatus\t" + status + "\n" }

func TestATrunkThatIsUnpluggedIsToldOnceAndOnceMoreWhenItIsBack(t *testing.T) {
	b := benchFor(t)
	b.db.Create(&models.Gateway{GatewayName: "main", Proxy: "sip.c.test", Ping: "30", Enabled: true})
	b.reply["gateway main"] = status("NOREG", "UP (ping)")
	want(t, "works", b.pass(5*time.Minute))
	b.reply["gateway main"] = status("NOREG", "DOWN (ping)")
	want(t, "a blip", b.pass(time.Minute))
	b.reply["gateway main"] = status("NOREG", "UP (ping)")
	want(t, "over before it was told", b.pass(5*time.Minute))

	b.reply["gateway main"] = status("NOREG", "DOWN (ping)")
	want(t, "down", b.pass(3*time.Hour), "root@x.test | Trunk main doesn't work | …The carrier at sip.c.test doesn't answer…https://x.test/system/trunks")
	if open, _ := models.OpenAlerts(b.db, 0); len(open) != 1 {
		t.Fatalf("%+v", open)
	}
	delete(b.reply, "gateway main") // the switch doesn't answer
	want(t, "not known", b.pass(time.Hour))
	b.reply["gateway main"] = status("NOREG", "UP (ping)")
	want(t, "back", b.pass(time.Hour), "root@x.test | Resolved: Trunk main doesn't work | Trunk main works again. It started Jan 5")
	if open, _ := models.OpenAlerts(b.db, 0); len(open) != 0 {
		t.Fatalf("%+v", open)
	}
}

func TestATrunkWithoutAPingIsJudgedByItsCalls(t *testing.T) {
	b := benchFor(t)
	b.db.Create(&models.Gateway{GatewayName: "main", Proxy: "sip.c.test", Enabled: true})
	b.reply["gateway main"] = status("NOREG", "UP")
	for range 5 {
		b.Leg("main", "+15550001", false, "NORMAL_TEMPORARY_FAILURE", "503")
	}
	want(t, "one number that fails", b.pass(5*time.Minute))
	b.Leg("main", "+15550002", false, "USER_BUSY", "486")
	for i := range 3 {
		b.Leg("main", fmt.Sprint(i), false, "CALL_REJECTED", "403")
	}
	b.Leg("main", "9", false, "ORIGINATOR_CANCEL", "")
	want(t, "refused", b.pass(10*time.Minute), "The last 3 calls out on it failed: the carrier refuses the calls.")
	want(t, "no calls since", b.pass(time.Hour))
	b.Leg("main", "9", true, "", "")
	want(t, "one that got through", b.pass(5*time.Minute), "Resolved")
}

func TestATenantsOwnTrunkIsToldToItsAdmins(t *testing.T) {
	b := benchFor(t)
	one := uint(1)
	b.db.Create(&models.RoutingGrant{TenantID: 1, Kind: models.GrantOwnTrunks})
	g := models.Gateway{GatewayName: "theirs", Proxy: "sip.c.test", Register: true, ByTenant: true, TenantID: &one, Enabled: true}
	b.db.Create(&g)
	b.reply["gateway theirs"] = status("FAIL_WAIT", "DOWN")
	want(t, "can't sign in", b.pass(10*time.Minute), "a@h.test | Trunk theirs doesn't work (Harbour) | …It can't sign in…https://x.test/t/1/admin/own-trunks")
	b.db.Model(&g).Update("enabled", false)
	want(t, "turned off", b.pass(10*time.Minute))
	if open, _ := models.OpenAlerts(b.db, 1); len(open) != 0 {
		t.Fatalf("%+v", open)
	}
}

func TestAnEmailThatCantBeSentIsTriedAgain(t *testing.T) {
	b := benchFor(t)
	b.db.Create(&models.Gateway{GatewayName: "main", Proxy: "c", Ping: "30", Enabled: true})
	b.reply["gateway main"] = status("NOREG", "DOWN")
	b.mailOK = false
	want(t, "no email server", b.pass(20*time.Minute))
	b.mailOK = true
	want(t, "once there is one", b.pass(20*time.Minute), "Trunk main doesn't work")
}

func TestALongWaitIsToldAtOnce(t *testing.T) {
	b := benchFor(t)
	b.db.Create(&models.Queue{TenantID: 1, Name: "Support", Extension: "700", Enabled: true, AlertWait: 300, AlertEmails: "lead@h.test"})
	members := func(waited ...int) string {
		out := "cid_number|cid_name|joined_epoch|state\n"
		for _, s := range waited {
			out += fmt.Sprintf("555|Pat|%d|Waiting\n", models.SwitchNow().Unix()-int64(s))
		}
		return out + "+OK\n"
	}
	b.reply["list agents"] = "name|state\n+OK\n"
	b.reply["list members"] = members(200)
	want(t, "not long yet", b.pass(time.Minute))
	b.reply["list members"] = members(305, 20)
	got := b.pass(20 * time.Minute)
	want(t, "long", got, "a@h.test | Long wait in Support (Harbour) | …longer than the 5 minutes set for it. 2 callers are waiting.…/t/1/admin/queues/wallboard?queue=1", "lead@h.test | Long wait")
	b.reply["list members"] = members()
	want(t, "over", b.pass(10*time.Minute), "a@h.test | Resolved: Long wait in Support (Harbour)", "lead@h.test | Resolved")
}

func TestADaysShareIsToldOnceADay(t *testing.T) {
	b := benchFor(t)
	b.db.Create(&models.Queue{TenantID: 1, Name: "Support", Extension: "700", Enabled: true, AlertShare: 80, AnswerWithin: 20})
	visits := func(n, wait int, outcome string) {
		for range n {
			b.db.Create(&models.QueueVisit{TenantID: 1, QueueID: 1, JoinedAt: b.at, Outcome: outcome, WaitSec: wait})
		}
	}
	visits(4, 90, models.VisitAbandoned)
	want(t, "too few calls to tell", b.pass(10*time.Minute))
	visits(4, 10, models.VisitAnswered)
	want(t, "half", b.pass(30*time.Minute), "50% of today's 8 calls to Support were answered within 20 seconds. The alert is set at 80%.")
	visits(20, 10, models.VisitAnswered)
	want(t, "better", b.pass(30*time.Minute), "Resolved…85.7% of today's 28 calls")
	visits(20, 90, models.VisitAnswered)
	want(t, "worse again the same day", b.pass(30*time.Minute))
	b.at = b.at.Add(24 * time.Hour)
	want(t, "the next day, before any calls", b.pass(10*time.Minute))
	visits(6, 90, models.VisitAnswered)
	want(t, "and after", b.pass(10*time.Minute), "0% of today's 6 calls")
}

func TestBansAreToldOnceUntilADayWithoutAny(t *testing.T) {
	b := benchFor(t)
	b.db.Create(&models.Extension{TenantID: 1, Extension: "1001"})
	ban := func(ip, source, domain, ext string) {
		b.db.Create(&models.BannedIP{IP: ip, Source: source, Reason: "failed sign-ins", Failures: 10, BannedAt: b.at, Domain: domain, Extension: ext})
	}
	ban("192.0.2.9", "manual", "", "")
	want(t, "an admin's own ban", b.pass(5*time.Minute))
	ban("192.0.2.1", "sentry", "h.test", "9999")
	want(t, "the first", b.pass(time.Hour), "root@x.test | Addresses banned for attacks | …1 address was banned…192.0.2.1")
	ban("192.0.2.2", "sentry", "H.test", "1001")
	got := b.pass(time.Hour)
	want(t, "one after an extension there is", got, "a@h.test | Wrong passwords for extension 1001 (Harbour)", "root@x.test | Wrong passwords for extension 1001 (Harbour)")
	open, _ := models.OpenAlerts(b.db, 0)
	if len(open) != 1 || !strings.HasPrefix(open[0].Text, "2 addresses were banned") {
		t.Fatalf("%+v", open)
	}
	want(t, "a day later", b.pass(25*time.Hour), "No address was banned", "Resolved: Wrong passwords", "Resolved: Wrong passwords")
}
