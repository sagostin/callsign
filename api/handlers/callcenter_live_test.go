package handlers

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

// fakeCallcenter answers callcenter_config the way mod_callcenter does:
// arguments are split on spaces, unless they are in single quotes.
type fakeCallcenter struct {
	mu     sync.Mutex
	queues map[string]bool
	tiers  map[string]string // queue|agent → level|position
	agents map[string]string // name → status
	set    map[string]string // "setting agent" → value
	broken string            // commands with this in them fail

	statuses []string // every status accepted, in order
	sent     []string // every command, as received
}

func splitArgs(s string) []string {
	var args []string
	for i, part := range strings.Split(s, "'") {
		if i%2 == 1 {
			args = append(args, part)
		} else {
			args = append(args, strings.Fields(part)...)
		}
	}
	return args
}

func (f *fakeCallcenter) answer(cmd string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.sent = append(f.sent, cmd)
	a := splitArgs(cmd)
	if cmd == "show channels as json" {
		return `{"row_count":0}`
	}
	if f.broken != "" && strings.Contains(cmd, f.broken) {
		return "-ERR broken\n"
	}
	if len(a) < 3 || a[0] != "callcenter_config" {
		return "-ERR Invalid!\n"
	}
	switch verb, a := a[1]+" "+a[2], a[3:]; {
	case verb == "queue load":
		f.queues[a[0]] = true
		return "+OK\n"
	case verb == "queue reload" && !f.queues[a[0]]:
		return "-ERR Invalid Queue not found!\n"
	case verb == "queue unload":
		delete(f.queues, a[0])
	case verb == "tier list":
		out := "queue|agent|state|level|position\n"
		for k, v := range f.tiers {
			q, agent, _ := strings.Cut(k, "|")
			out += q + "|" + agent + "|Ready|" + v + "\n"
		}
		return out + "+OK\n"
	case verb == "tier add":
		if !f.queues[a[0]] {
			return "-ERR Queue not found!\n"
		}
		f.tiers[a[0]+"|"+a[1]] = a[2] + "|" + a[3]
	case verb == "tier del":
		delete(f.tiers, a[0]+"|"+a[1])
	case verb == "agent list":
		out := "name|status\n"
		for n, s := range f.agents {
			out += n + "|" + s + "\n"
		}
		return out + "+OK\n"
	case verb == "agent add":
		f.agents[a[0]] = "Logged Out"
	case verb == "agent del":
		delete(f.agents, a[0])
	case verb == "agent set" && a[0] == "status":
		if _, ok := f.agents[a[1]]; !ok {
			return "-ERR Agent not found!\n"
		}
		f.agents[a[1]] = a[2]
		f.statuses = append(f.statuses, a[2])
	case verb == "agent set" && a[0] != "contact":
		if f.set == nil {
			f.set = map[string]string{}
		}
		f.set[a[0]+" "+a[1]] = a[2]
	case verb == "queue count" && a[0] == "agents":
		n := 0
		for k := range f.tiers {
			if q, agent, _ := strings.Cut(k, "|"); q == a[1] && (len(a) < 3 || f.agents[agent] == a[2]) {
				n++
			}
		}
		return fmt.Sprintln(n)
	case verb == "queue list" && len(a) == 0:
		out := "name|strategy\n"
		for q := range f.queues {
			out += q + "|longest-idle-agent\n"
		}
		return out + "+OK\n"
	case verb == "queue list" && a[0] == "agents":
		out := "name|status|state\n"
		for k := range f.tiers {
			if q, agent, _ := strings.Cut(k, "|"); q == a[1] {
				out += agent + "|" + f.agents[agent] + "|Waiting\n"
			}
		}
		return out + "+OK\n"
	case verb == "queue list" && a[0] == "members":
		if !f.queues[a[1]] {
			return "+OK\n"
		}
		return "queue|cid_number|state\n" + a[1] + "|1|Waiting\n" + a[1] + "|2|Answered\n+OK\n"
	}
	return "+OK\n"
}

// connect returns a manager whose commands f answers.
func (f *fakeCallcenter) connect(t *testing.T) *esl.Manager {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer c.Close()
		r := bufio.NewReader(c)
		read := func() (first string, ok bool) {
			for {
				l, err := r.ReadString('\n')
				if err != nil {
					return "", false
				}
				if l = strings.TrimSpace(l); l == "" && first != "" {
					return first, true
				} else if first == "" {
					first = l
				}
			}
		}
		fmt.Fprint(c, "Content-Type: auth/request\n\n")
		read()
		fmt.Fprint(c, "Content-Type: command/reply\nReply-Text: +OK accepted\n\n")
		for {
			cmd, ok := read()
			if !ok {
				return
			}
			out := f.answer(strings.TrimPrefix(cmd, "api "))
			fmt.Fprintf(c, "Content-Type: api/response\nContent-Length: %d\n\n%s", len(out), out)
		}
	}()
	client := esl.NewClient("127.0.0.1", ln.Addr().(*net.TCPAddr).Port, "x")
	if err := client.Connect(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(client.Close)
	m := esl.NewManager(nil, nil)
	m.Client = client
	return m
}

// A queue with a space in its name got no agents when it was saved, and
// stayed on the switch when it was deleted.
func TestQueueNameWithSpaceReachesSwitch(t *testing.T) {
	f := newRGQFixture(t)
	if err := f.db.AutoMigrate(&models.SettingValue{}, &models.CallRecord{}); err != nil {
		t.Fatal(err)
	}
	sw := &fakeCallcenter{queues: map[string]bool{}, tiers: map[string]string{}, agents: map[string]string{}}
	h := &Handler{DB: f.db, ESLManager: sw.connect(t)}
	f.app.Get("/live", h.GetLiveQueueStats)
	var tenant models.Tenant
	if err := f.db.First(&tenant, 1).Error; err != nil {
		t.Fatal(err)
	}
	q := models.Queue{TenantID: 1, Name: "Sales Main", Extension: "7001", Enabled: true}
	if err := f.db.Create(&q).Error; err != nil {
		t.Fatal(err)
	}
	agent := "1001@" + tenant.Domain
	if err := f.db.Create(&models.QueueAgent{TenantID: 1, QueueID: q.ID, AgentName: agent, TierLevel: 1, TierPosition: 1}).Error; err != nil {
		t.Fatal(err)
	}

	h.syncQueueLive(1, q.ID, "")
	full := "Sales Main@" + tenant.Domain
	if !sw.queues[full] || sw.tiers[full+"|"+agent] == "" {
		t.Fatalf("after saving: queues %v, tiers %v", sw.queues, sw.tiers)
	}

	// The operator panel's counts: a caller an agent answered isn't waiting.
	sw.agents[agent] = "Available"
	resp, err := f.app.Test(httptest.NewRequest("GET", "/live", nil), -1)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	for _, want := range []string{`"name":"Sales Main"`, `"waiting_calls":1`, `"available_agents":1`, `"total_agents":1`} {
		if !strings.Contains(string(body), want) {
			t.Errorf("live stats lack %s: %s", want, body)
		}
	}

	// A skill of an agent's is one more queue, until they don't have it.
	var ext models.Extension
	f.db.Where("tenant_id = 1 AND extension = ?", "1001").First(&ext)
	f.db.Model(&models.QueueAgent{}).Where("queue_id = ?", q.ID).Update("extension_id", ext.ID)
	skills := func(has ...uint) {
		t.Helper()
		if err := models.SaveQueueSkills(f.db, 1, []models.QueueSkill{{ID: 1, Name: "Spanish", ExtensionIDs: has}}); err != nil {
			t.Fatal(err)
		}
		h.syncTenantSkills(1)
	}
	spanish := "Sales Main~s1@" + tenant.Domain
	skills(ext.ID)
	if !sw.queues[spanish] || sw.tiers[spanish+"|"+agent] != "0|1" {
		t.Errorf("with the skill: queues %v, tiers %v", sw.queues, sw.tiers)
	}
	if skills(); sw.queues[spanish] || sw.tiers[spanish+"|"+agent] != "" || !sw.queues[full] || len(sw.agents) != 1 {
		t.Errorf("without it: queues %v, tiers %v, agents %v", sw.queues, sw.tiers, sw.agents)
	}
	skills(ext.ID)

	f.db.Model(&q).Update("name", "Sales Desk")
	h.syncQueueLive(1, q.ID, "Sales Main")
	renamed := "Sales Desk@" + tenant.Domain
	if sw.queues[full] || sw.tiers[full+"|"+agent] != "" || !sw.queues[renamed] || sw.tiers[renamed+"|"+agent] == "" {
		t.Fatalf("after renaming: queues %v, tiers %v", sw.queues, sw.tiers)
	}

	f.db.Where("queue_id = ?", q.ID).Delete(&models.QueueAgent{})
	f.db.Delete(&q)
	h.syncQueueLive(1, q.ID, "Sales Desk")
	if len(sw.queues) != 0 || len(sw.tiers) != 0 || len(sw.agents) != 0 {
		t.Fatalf("after deleting: queues %v, tiers %v, agents %v", sw.queues, sw.tiers, sw.agents)
	}
}

// Turning a queue or the module off, moving an agent and changing the hold
// music each send the whole name, in quotes.
func TestQueueCommandsQuoteTheName(t *testing.T) {
	f := newRGQFixture(t)
	if err := f.db.AutoMigrate(&models.SettingValue{}, &models.ModuleState{}); err != nil {
		t.Fatal(err)
	}
	sw := &fakeCallcenter{queues: map[string]bool{}, tiers: map[string]string{}, agents: map[string]string{}}
	h := &Handler{DB: f.db, ESLManager: sw.connect(t)}
	var tenant models.Tenant
	if err := f.db.First(&tenant, 1).Error; err != nil {
		t.Fatal(err)
	}
	q := models.Queue{TenantID: 1, Name: "Sales Main", Extension: "7001", Enabled: true}
	if err := f.db.Create(&q).Error; err != nil {
		t.Fatal(err)
	}
	agent := "1001@" + tenant.Domain
	row := models.QueueAgent{TenantID: 1, QueueID: q.ID, AgentName: agent, TierLevel: 1, TierPosition: 1}
	if err := f.db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	arg := "'Sales Main@" + tenant.Domain + "'"
	step := func(what string, run func(), want ...string) {
		t.Helper()
		sw.mu.Lock()
		sw.sent = nil
		sw.mu.Unlock()
		run()
		sw.mu.Lock()
		defer sw.mu.Unlock()
		sent := "\n" + strings.Join(sw.sent, "\n") + "\n"
		for _, w := range want {
			if !strings.Contains(sent, "\ncallcenter_config "+w+"\n") {
				t.Errorf("%s: %q not sent, only:%s", what, w, sent)
			}
		}
	}
	module := func(on bool) func() {
		return func() {
			if err := models.SetTenantModule(f.db, 1, models.ModuleCallCenter, &on); err != nil {
				t.Fatal(err)
			}
			h.syncTenantQueues(1)
		}
	}
	save := func() { h.syncQueueLive(1, q.ID, "") }

	step("saving", save, "queue reload "+arg, "queue load "+arg,
		fmt.Sprintf("tier add %s %s %d 1", arg, agent, row.SwitchLevel()))
	step("moving an agent", func() {
		f.db.Model(&row).Update("tier_position", 2)
		save()
	}, "tier set position "+arg+" "+agent+" 2", fmt.Sprintf("tier set level %s %s %d", arg, agent, row.SwitchLevel()))
	step("changing the hold music", func() { h.reloadQueueMusic(1) }, "queue reload "+arg)
	step("module off", module(false), "queue unload "+arg)
	step("module on", module(true), "queue load "+arg)
	step("removing an agent", func() {
		f.db.Delete(&row)
		save()
	}, "tier del "+arg+" "+agent)
	step("disabling", func() {
		f.db.Model(&q).Update("enabled", false)
		save()
	}, "queue unload "+arg)
	if len(sw.queues) != 0 {
		t.Errorf("a disabled queue is still loaded: %v", sw.queues)
	}
}

// Pausing an agent only changed the database, for one queue, so they were
// still rung.
func TestPauseReachesSwitchAndEveryQueue(t *testing.T) {
	f := newRGQFixture(t)
	const agent = "1001@one.test"
	sw := &fakeCallcenter{queues: map[string]bool{}, tiers: map[string]string{}, agents: map[string]string{agent: "Logged Out"}}
	h := &Handler{DB: f.db, ESLManager: sw.connect(t)}
	f.app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1, Role: models.RoleTenantAdmin})
		c.Locals("role", models.RoleTenantAdmin)
		return c.Next()
	})
	f.app.Post("/queues/:id/agents/:agentId/pause", h.PauseQueueAgent)
	f.app.Post("/queues/:id/agents/:agentId/unpause", h.UnpauseQueueAgent)
	for q := uint(1); q <= 2; q++ {
		if err := f.db.Create(&models.QueueAgent{TenantID: 1, QueueID: q, AgentName: agent, Status: models.AgentStatusLoggedOut}).Error; err != nil {
			t.Fatal(err)
		}
	}
	check := func(verb string, code int, want models.AgentStatus) {
		t.Helper()
		if st, raw := doJSON(t, f.app, "POST", "/queues/1/agents/1/"+verb, ""); st != code {
			t.Fatalf("%s: %d %s, want %d", verb, st, raw, code)
		}
		var saved []models.AgentStatus
		f.db.Model(&models.QueueAgent{}).Order("id").Pluck("status", &saved)
		if len(saved) != 2 || saved[0] != want || saved[1] != want {
			t.Errorf("%s: saved %q, want %q in both queues", verb, saved, want)
		}
		if got, ok := sw.agents[agent]; ok && got != string(want) {
			t.Errorf("%s: the switch has %q, want %q", verb, got, want)
		}
	}
	// Someone who isn't signed in can't be paused, nor signed in by resuming.
	check("pause", 409, models.AgentStatusLoggedOut)
	check("unpause", 409, models.AgentStatusLoggedOut)

	f.db.Model(&models.QueueAgent{}).Where("1 = 1").Update("status", models.AgentStatusAvailable)
	sw.agents[agent] = "Available"
	check("pause", 200, models.AgentStatusOnBreak)
	check("unpause", 200, models.AgentStatusAvailable)

	// The switch refuses: nothing is saved.
	delete(sw.agents, agent)
	check("pause", 500, models.AgentStatusAvailable)

	// Nor when it can't be reached.
	h.ESLManager.Client.Close()
	check("pause", 503, models.AgentStatusAvailable)
	h.ESLManager = nil
	check("pause", 503, models.AgentStatusAvailable)
}

// Signing in or out from a phone was saved and confirmed even if the switch
// didn't take it, and a change that couldn't be saved stayed on the switch.
func TestAgentStatusChangesTogether(t *testing.T) {
	f := newRGQFixture(t)
	const agent = "1001@one.test"
	sw := &fakeCallcenter{queues: map[string]bool{}, tiers: map[string]string{}, agents: map[string]string{agent: "Available"}}
	m := sw.connect(t)
	if err := f.db.Create(&models.QueueAgent{TenantID: 1, QueueID: 1, AgentName: agent, Status: models.AgentStatusAvailable}).Error; err != nil {
		t.Fatal(err)
	}
	check := func(when string, to models.AgentStatus, ok bool, saved models.AgentStatus, live string) {
		t.Helper()
		if err := esl.SetAgentStatus(f.db, m, 1, "one.test", agent, to); (err == nil) != ok {
			t.Errorf("%s: %v", when, err)
		}
		var row models.QueueAgent
		f.db.First(&row)
		sw.mu.Lock()
		defer sw.mu.Unlock()
		if row.Status != saved || sw.agents[agent] != live {
			t.Errorf("%s: saved %q and live %q, want %q and %q", when, row.Status, sw.agents[agent], saved, live)
		}
	}
	sw.broken = "set status"
	check("refused", models.AgentStatusLoggedOut, false, models.AgentStatusAvailable, "Available")
	sw.broken = ""

	// A deferred foreign key makes COMMIT itself fail, after the switch has
	// taken the new status.
	one, err := f.db.DB()
	if err != nil {
		t.Fatal(err)
	}
	one.SetMaxOpenConns(1)
	for _, q := range []string{
		"PRAGMA foreign_keys = ON",
		"CREATE TABLE parent (id INTEGER PRIMARY KEY)",
		"CREATE TABLE child (id INTEGER REFERENCES parent(id) DEFERRABLE INITIALLY DEFERRED)",
		"CREATE TRIGGER fail_commit AFTER UPDATE ON queue_agents BEGIN INSERT INTO child VALUES (1); END",
	} {
		if err := f.db.Exec(q).Error; err != nil {
			t.Fatal(err)
		}
	}
	check("not saved", models.AgentStatusLoggedOut, false, models.AgentStatusAvailable, "Available")
	sw.mu.Lock()
	tried := sw.statuses
	sw.mu.Unlock()
	if fmt.Sprint(tried) != "[Logged Out Available]" {
		t.Errorf("the switch was told %q, want the change and then the old status", tried)
	}
	if err := f.db.Exec("DROP TRIGGER fail_commit").Error; err != nil {
		t.Fatal(err)
	}

	check("signed out", models.AgentStatusLoggedOut, true, models.AgentStatusLoggedOut, "Logged Out")
	check("signed in", models.AgentStatusAvailable, true, models.AgentStatusAvailable, "Available")

	// Someone the switch doesn't have can sign out, but not in.
	sw.mu.Lock()
	delete(sw.agents, agent)
	sw.mu.Unlock()
	check("unknown, out", models.AgentStatusLoggedOut, true, models.AgentStatusLoggedOut, "")
	check("unknown, in", models.AgentStatusAvailable, false, models.AgentStatusLoggedOut, "")

	if err := esl.SetAgentStatus(f.db, m, 2, "two.test", agent, models.AgentStatusLoggedOut); !errors.Is(err, gorm.ErrRecordNotFound) {
		t.Errorf("another tenant's agent: %v", err)
	}
}

// Queues' wrap-up time and delays never reached their agents.
func TestAgentsGetTheirQueuesDelays(t *testing.T) {
	f := newRGQFixture(t)
	const agent = "1001@one.test"
	sw := &fakeCallcenter{queues: map[string]bool{}, tiers: map[string]string{}, agents: map[string]string{}}
	h := &Handler{DB: f.db, ESLManager: sw.connect(t)}
	want := func(when, wrap, noAnswer, missed string) {
		t.Helper()
		sw.mu.Lock()
		defer sw.mu.Unlock()
		for name, v := range map[string]string{"wrap_up_time": wrap, "no_answer_delay_time": noAnswer, "reject_delay_time": "60", "busy_delay_time": "60", "max_no_answer": missed} {
			if got := sw.set[name+" "+agent]; got != v {
				t.Errorf("%s: %s is %q, want %q", when, name, got, v)
			}
		}
	}
	agents := fmt.Sprintf(`"agents":[{"extension_id":%d}]`, f.ext["1001"])
	var a, b models.Queue
	f.do(t, "POST", "/queues", `{"name":"Sales","extension":"600",`+agents+`}`, 201, &a)
	h.syncQueueLive(1, a.ID, "")
	want("defaults", "10", "60", "3")

	f.do(t, "PUT", fmt.Sprintf("/queues/%d", a.ID), `{"wrap_up_time":0,"no_answer_delay_time":5,"max_no_answer":0}`, 200, nil)
	h.syncQueueLive(1, a.ID, "Sales")
	want("zeros", "0", "5", "0")

	// In two queues: the longest delay, and the lowest limit that is one.
	f.do(t, "POST", "/queues", `{"name":"Support","extension":"601","wrap_up_time":30,"no_answer_delay_time":0,"max_no_answer":4,`+agents+`}`, 201, &b)
	if b.NoAnswerDelayTime != 0 {
		t.Errorf("a new queue's 0 was saved as %d", b.NoAnswerDelayTime)
	}
	h.syncQueueLive(1, b.ID, "")
	want("two queues", "30", "5", "4")

	f.do(t, "PUT", fmt.Sprintf("/queues/%d", b.ID), `{"enabled":false}`, 200, nil)
	h.syncQueueLive(1, b.ID, "Support")
	want("second queue off", "0", "5", "0")

	for _, bad := range []string{`{"wrap_up_time":-1}`, `{"wrap_up_time":3601}`, `{"max_no_answer":101}`} {
		f.do(t, "PUT", fmt.Sprintf("/queues/%d", a.ID), bad, 400, nil)
	}
}
