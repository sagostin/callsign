package messaging

import (
	"errors"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"
)

func TestKeyword(t *testing.T) {
	cases := map[string]string{
		"STOP": KeywordStop, " stop ": KeywordStop, "Stop.": KeywordStop, "stop all": KeywordStop,
		"Unsubscribe": KeywordStop, "quit!": KeywordStop, "START": KeywordStart, "unstop": KeywordStart,
		"help": KeywordHelp, "HELP?": KeywordHelp,
		"please stop texting me": "", "stopping by later": "", "": "", "hello": "",
	}
	for in, want := range cases {
		if got, _ := Keyword(in); got != want {
			t.Errorf("Keyword(%q) = %q, want %q", in, got, want)
		}
	}
}

// complianceManager: tenant 1 with one shared SMS number on a loaded
// connector (sends are queued, never sent).
func complianceManager(t *testing.T) (*Manager, *models.MessagingProvider) {
	db := testDB(t)
	db.AutoMigrate(&models.MessagingOptOut{}, &models.MessagingAutoReply{}, &models.MessagingSettings{},
		&models.TenantProfile{}, &models.EventSubscription{}, &models.EventOutbox{})
	conn := models.MessagingProvider{Name: "C", Type: "telnyx", Enabled: true, APIKeyEncrypted: models.SealSecret("k")}
	db.Create(&conn)
	db.Create(&models.Tenant{ID: 1, Name: "Harbour Hotel", Domain: "t.test", Enabled: true})
	db.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550100", SMSEnabled: true, SMSMode: "shared", SMSProviderID: &conn.ID})
	m := &Manager{DB: db, Config: &config.Config{}, Queue: NewQueueWorker(db, nil)}
	m.Reload()
	return m, &conn
}

func queued(m *Manager) []models.MessageQueueItem {
	var items []models.MessageQueueItem
	m.DB.Order("id").Find(&items)
	return items
}

func TestOptOut(t *testing.T) {
	m, conn := complianceManager(t)
	guest := "+15125559001"
	in := func(body string) {
		t.Helper()
		if err := m.routeInbound(conn, "+15125550100", guest, body, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	send := func() error {
		return m.Send(Outbound{TenantID: 1, From: "+15125550100", To: guest, Body: "Your room is ready"})
	}
	if err := send(); err != nil {
		t.Fatal(err)
	}

	in("Stop")
	if !OptedOut(m.DB, 1, "+15125550100", guest) {
		t.Fatal("STOP didn't opt out")
	}
	items := queued(m)
	if len(items) != 2 || items[1].Body != "You won't get any more texts from Harbour Hotel at this number. Reply START to get them again." {
		t.Fatalf("STOP reply: %+v", items)
	}
	// Written differently, it's the same person.
	if err := m.Send(Outbound{TenantID: 1, From: "+15125550100", To: "(512) 555-9001", Body: "x"}); !errors.Is(err, ErrOptedOut) {
		t.Fatalf("send after STOP: %v", err)
	}
	if err := m.CheckSend(1, "5125550100", "512-555-9001"); !errors.Is(err, ErrOptedOut) {
		t.Fatalf("CheckSend after STOP: %v", err)
	}
	// The STOP text itself still reached the inbox.
	var stored int64
	m.DB.Model(&models.ChatMessage{}).Count(&stored)
	if stored != 1 {
		t.Fatalf("inbox has %d messages", stored)
	}

	// A second STOP within the hour: still opted out, no second reply.
	in("STOP")
	if n := len(queued(m)); n != 2 {
		t.Fatalf("second STOP replied again: %d items", n)
	}
	var rows int64
	m.DB.Model(&models.MessagingOptOut{}).Count(&rows)
	if rows != 1 {
		t.Fatalf("%d opt-out rows", rows)
	}

	in("start")
	if OptedOut(m.DB, 1, "+15125550100", guest) {
		t.Fatal("START didn't opt back in")
	}
	if items := queued(m); len(items) != 3 || items[2].Body != "You'll get texts from Harbour Hotel at this number again. Reply STOP to stop them." {
		t.Fatalf("START reply: %+v", items)
	}
	if err := send(); err != nil {
		t.Fatalf("send after START: %v", err)
	}

	// The tenant's own HELP text, and turning replies off.
	m.DB.Create(&models.MessagingSettings{TenantID: 1, AutoReplies: true, HelpReply: "{name} front desk: call 512-555-0100."})
	in("HELP")
	if items := queued(m); items[len(items)-1].Body != "Harbour Hotel front desk: call 512-555-0100." {
		t.Fatalf("HELP reply: %q", items[len(items)-1].Body)
	}
	m.DB.Model(&models.MessagingSettings{}).Where("tenant_id = 1").Update("auto_replies", false)
	before := len(queued(m))
	in("STOP")
	if len(queued(m)) != before || !OptedOut(m.DB, 1, "+15125550100", guest) {
		t.Fatal("with replies off, STOP must opt out without replying")
	}

	// A carrier that answers keywords itself: opt-out recorded, no reply.
	m.DB.Model(&models.MessagingSettings{}).Where("tenant_id = 1").Update("auto_replies", true)
	conn.HandlesOptOut = true
	other := "+15125559002"
	if err := m.routeInbound(conn, "+15125550100", other, "STOP", "", nil); err != nil {
		t.Fatal(err)
	}
	if len(queued(m)) != before || !OptedOut(m.DB, 1, "+15125550100", other) {
		t.Fatal("carrier-handled STOP: want opt-out and no reply")
	}

	// Opt-outs are per number and per tenant.
	m.DB.Create(&models.Destination{TenantID: 1, DestinationNumber: "+15125550111", SMSEnabled: true, SMSMode: "shared", SMSProviderID: &conn.ID})
	if err := m.Send(Outbound{TenantID: 1, From: "+15125550111", To: guest, Body: "from the spa"}); err != nil {
		t.Fatalf("other number blocked: %v", err)
	}
}

func TestAutoReplyCooldown(t *testing.T) {
	m, _ := complianceManager(t)
	now := time.Now()
	if !m.claimAutoReply(1, "+15125550100", "+15125559001", KeywordHelp, now) {
		t.Fatal("first reply refused")
	}
	if m.claimAutoReply(1, "+15125550100", "+15125559001", KeywordHelp, now.Add(30*time.Minute)) {
		t.Fatal("second reply within the hour allowed")
	}
	if !m.claimAutoReply(1, "+15125550100", "+15125559001", KeywordStop, now.Add(30*time.Minute)) {
		t.Fatal("a different reply was held back")
	}
	if !m.claimAutoReply(1, "+15125550100", "+15125559001", KeywordHelp, now.Add(61*time.Minute)) {
		t.Fatal("reply after the hour refused")
	}
}

func TestTextLimits(t *testing.T) {
	m, conn := complianceManager(t)
	plan := models.TenantProfile{Name: "Small", MaxTextsMinute: -1, MaxTextsDay: 3, MaxTextsMonth: 5}
	m.DB.Create(&plan)
	m.DB.Model(&models.Tenant{}).Where("id = 1").Update("profile_id", plan.ID)
	send := func(to string) error {
		return m.Send(Outbound{TenantID: 1, From: "+15125550100", To: to, Body: "hi"})
	}
	for i := 0; i < 3; i++ {
		if err := send("+15125559001"); err != nil {
			t.Fatal(err)
		}
	}
	var le *LimitError
	if err := send("+15125559001"); !errors.As(err, &le) || le.Period != "a day" || le.Limit != 3 {
		t.Fatalf("4th text today: %v", err)
	}
	// Replies to keywords still go.
	if err := m.routeInbound(conn, "+15125550100", "+15125559003", "HELP", "", nil); err != nil {
		t.Fatal(err)
	}
	if n := len(queued(m)); n != 4 {
		t.Fatalf("HELP reply over the limit: %d items", n)
	}
	if u := UsageOf(m.DB, 1, time.Now()); u.Day != 3 {
		t.Fatalf("the HELP reply counted toward the plan: %d today", u.Day)
	}
	// Yesterday's texts count for the month, not for today.
	m.DB.Model(&models.MessageQueueItem{}).Where("1 = 1").Update("created_at", time.Now().UTC().Add(-26*time.Hour))
	if time.Now().In(models.TenantLocation(m.DB, 1)).Day() > 2 {
		for i := 0; i < 2; i++ { // 3 so far this month (the HELP reply doesn't count)
			if err := send("+15125559001"); err != nil {
				t.Fatalf("new day: %v", err)
			}
		}
		if err := send("+15125559001"); !errors.As(err, &le) || le.Period != "a month" {
			t.Fatalf("6th text this month: %v", err)
		}
	}
	u := UsageOf(m.DB, 1, time.Now())
	if u.DayLimit != 3 || u.MonthLimit != 5 || u.MinuteLimit != -1 {
		t.Fatalf("usage limits %+v", u)
	}

	// Per minute.
	m.DB.Model(&plan).Updates(map[string]interface{}{"max_texts_minute": 1, "max_texts_day": -1, "max_texts_month": -1})
	m.DB.Where("1 = 1").Delete(&models.MessageQueueItem{})
	if err := send("+15125559001"); err != nil {
		t.Fatal(err)
	}
	if err := send("+15125559002"); !errors.As(err, &le) || le.Period != "a minute" {
		t.Fatalf("2nd text this minute: %v", err)
	}
	// No plan: no limits.
	m.DB.Model(&models.Tenant{}).Where("id = 1").Update("profile_id", nil)
	if err := send("+15125559002"); err != nil {
		t.Fatalf("no plan: %v", err)
	}
}

func TestTextingTurnedOff(t *testing.T) {
	m, conn := complianceManager(t)
	m.DB.AutoMigrate(&models.ModuleState{})
	set := func(on *bool) {
		t.Helper()
		if err := models.SetTenantModule(m.DB, 1, models.ModuleTexting, on); err != nil {
			t.Fatal(err)
		}
	}
	off := false
	set(&off)
	count := func(v interface{}, want int64) {
		t.Helper()
		var n int64
		m.DB.Model(v).Count(&n)
		if n != want {
			t.Errorf("%T: %d, want %d", v, n, want)
		}
	}

	out := Outbound{TenantID: 1, From: "+15125550100", To: "+15125559001", Body: "hi"}
	if err := m.Send(out); !errors.Is(err, ErrTextingOff) {
		t.Errorf("send: %v", err)
	}
	if err := m.CheckSend(1, out.From, out.To); !errors.Is(err, ErrTextingOff) {
		t.Errorf("check: %v", err)
	}
	count(&models.MessageQueueItem{}, 0)
	// An alert about an emergency call still goes.
	out.Emergency = true
	if err := m.Send(out); err != nil {
		t.Errorf("emergency alert: %v", err)
	}
	count(&models.MessageQueueItem{}, 1)

	// A number for integrations only keeps the text too: it would be lost.
	m.DB.Create(&models.EventSubscription{TenantID: 1, Events: []string{"message.received"}, Enabled: true})
	m.DB.Model(&models.Destination{}).Where("tenant_id = 1").Updates(map[string]interface{}{"sms_delivery": DeliveryWebhook, "sms_email_to": "desk@x.test"})
	for i, body := range []string{"hello", "STOP"} {
		if _, err := m.HandleInbound(conn, &InboundMessage{MessageID: string(rune('a' + i)), From: "+15125559001", To: "+15125550100", Body: body}); err != nil {
			t.Fatal(err)
		}
	}
	count(&models.ChatMessage{}, 2)
	count(&models.EventOutbox{}, 0)
	count(&models.MessageQueueItem{}, 1) // no STOP confirmation
	if !OptedOut(m.DB, 1, "+15125550100", "+15125559001") {
		t.Error("STOP must be honoured with texting off")
	}

	set(nil) // on again
	if err := m.Send(Outbound{TenantID: 1, From: "+15125550100", To: "+15125559002", Body: "hi"}); err != nil {
		t.Errorf("on again: %v", err)
	}
}
