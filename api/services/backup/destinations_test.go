package backup

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"callsign/models"

	"gorm.io/gorm"
)

// destinationsDB has the real tables of everything that stores a
// destination, and of everything one can point at.
func destinationsDB(t *testing.T, name string) *gorm.DB {
	t.Helper()
	db := openDB(t, name)
	run(t, db, `DROP TABLE destinations`, `DROP TABLE ivr_menus`, `DROP TABLE extensions`, `DROP TABLE default_outbound_routes`)
	if err := db.AutoMigrate(&models.Extension{}, &models.Destination{}, &models.RingGroup{}, &models.Queue{}, &models.IVRMenu{},
		&models.IVRMenuOption{}, &models.TimeCondition{}, &models.CallFlow{}, &models.Conference{}, &models.Bridge{}, &models.FaxBox{}, &models.DefaultOutboundRoute{}); err != nil {
		t.Fatal(err)
	}
	return db
}

func create(t *testing.T, db *gorm.DB, rows ...interface{}) {
	t.Helper()
	for _, r := range rows {
		if err := db.Create(r).Error; err != nil {
			t.Fatalf("%T: %v", r, err)
		}
	}
}

// importDestinations exports tenant 1 of a server where every place that
// stores a destination has one, and imports it on another server. It
// returns both servers, the new tenant's id and the export's manifest.
func importDestinations(t *testing.T) (src, dst *gorm.DB, tenant uint, info TenantInfo) {
	t.Helper()
	ScryptWorkFactor = 10
	t.Cleanup(func() { ScryptWorkFactor = 18 })
	one := uint(1)
	six := uint(6)
	src = destinationsDB(t, "src")
	run(t, src,
		`INSERT INTO tenants (id, uuid, name, domain) VALUES (1, '`+uTenant+`', 'Harbour Dental', 'harbour.example'), (2, 'b', 'Theirs', 'theirs.example')`)
	flow := models.IVRFlowData{Nodes: []models.IVRFlowNode{
		{ID: "go", Type: models.IVRNodeTransfer, Config: map[string]interface{}{"destType": "fax_box", "destTarget": "7"}},
		{ID: "queue", Type: models.IVRNodeQueue, Config: map[string]interface{}{"queueId": 5}},
		{ID: "group", Type: models.IVRNodeRingGroup, Config: map[string]interface{}{"groupId": "3"}},
		{ID: "again", Type: models.IVRNodeIVRMenu, Config: map[string]interface{}{"menuId": "9"}},
		{ID: "hours", Type: models.IVRNodeTimeCondition, Config: map[string]interface{}{"timeConditionId": 6}},
		{ID: "ext", Type: models.IVRNodeExtension, Config: map[string]interface{}{"extension": "7"}},
		{ID: "menu", Type: models.IVRNodeGather, Config: map[string]interface{}{"timeoutMs": 1234567890123, "options": []interface{}{
			map[string]interface{}{"digits": "1", "label": "Fax", "destType": "fax_box", "destTarget": "8", "note": "kept"},
			map[string]interface{}{"digits": "2", "destType": "ring_group", "destTarget": "12"},
		}}},
	}}
	create(t, src,
		&models.Extension{ID: 7, TenantID: 1, Extension: "7"},
		&models.FaxBox{ID: 7, TenantID: 1, Name: "Front desk", Enabled: true},
		&models.FaxBox{ID: 8, TenantID: 1, Name: "Billing", Extension: "13", Enabled: true},
		&models.FaxBox{ID: 9, TenantID: 2, Name: "Theirs", Enabled: true},
		// Group 3's id is group 4's number: an id is tried first.
		&models.RingGroup{ID: 3, TenantID: 1, Name: "Sales", Extension: "600",
			TimeoutDestinationType: "fax_box", TimeoutDestination: "8"},
		&models.RingGroup{ID: 4, TenantID: 1, Name: "Support", Extension: "3",
			TimeoutDestinationType: "ring_group", TimeoutDestination: "3"},
		// 12 is only a number here; the other server's next id is 12 too.
		&models.RingGroup{ID: 5, TenantID: 1, Name: "Night", Extension: "12",
			TimeoutDestinationType: "extension", TimeoutDestination: "7"},
		// Another tenant's group has the id of the number 12.
		&models.RingGroup{ID: 12, TenantID: 2, Name: "Private name", Extension: "601"},
		&models.Queue{ID: 5, TenantID: 1, Name: "Orders", Extension: "8000", ExitAction: "fax_box", ExitDestination: "7"},
		&models.TimeCondition{ID: 6, TenantID: 1, Name: "Hours", Extension: "7000",
			MatchDestType: "queue", MatchDestValue: "5", NoMatchDestType: "fax_box", NoMatchDestValue: "13",
			HolidayDestType: "voicemail", HolidayDestValue: "7"},
		&models.CallFlow{ID: 7, TenantID: 1, Name: "Day", Extension: "7100", Destinations: models.CallFlowDestinations{
			{Label: "Day", DestType: "fax_box", DestValue: "7"}, {Label: "Night", DestType: "ring_group", DestValue: "12"},
			{Label: "Away", DestType: "ivr", DestValue: "9"}}},
		&models.IVRMenu{ID: 9, TenantID: 1, Name: "Main", Extension: "9000", FlowData: flow},
		&models.IVRMenuOption{ID: 1, TenantID: 1, IVRMenuID: 9, Digits: "1", Action: "fax_box", ActionParam: "8"},
		&models.IVRMenuOption{ID: 2, TenantID: 1, IVRMenuID: 9, Digits: "2", Action: "transfer", ActionParam: "7"},
		&models.IVRMenuOption{ID: 3, TenantID: 1, IVRMenuID: 9, Digits: "3", Action: "call_flow", ActionParam: "7"},
		&models.Conference{ID: 7, TenantID: 1, Name: "Board", Extension: "3000"},
		&models.Bridge{ID: 7, TenantID: &one, Name: "Site B", Extension: "4000"},
		&models.DefaultOutboundRoute{ID: 1, TenantID: &one, Name: "Fax", Action: models.RouteInside, DestType: "fax_box", DestTarget: "7",
			TimeConditionID: &six, Tags: []string{"front"}},
	)
	for i, d := range [][2]string{{"fax_box", "7"}, {"fax_box", "13"}, {"extension", "7"}, {"external", "7"}, {"voicemail", "7"},
		{"ring_group", "12"}, {"ring_group", "3"}, {"queue", "5"}, {"time_condition", "6"}, {"conference", "7"},
		{"bridge", "7"}, {"ivr", "9"}, {"call_flow", "7"}, {"queue", "14"}} {
		create(t, src, &models.Destination{ID: uint(40 + i), TenantID: 1, DestinationNumber: fmt.Sprintf("+155501%02d", i),
			DestinationType: d[0], DestinationTarget: d[1]})
	}
	run(t, src, `UPDATE destinations SET caller_rules = '[{"name":"Labs","callers":["+1512*"],"destination_type":"fax_box","destination_target":"7","alert_info":""},{"name":"VIP","callers":["anonymous"],"destination_type":"ring_group","destination_target":"12","alert_info":""}]' WHERE id = 40`)

	// Postgres reads JSON columns as text; SQLite keeps what it was given.
	run(t, src, `UPDATE call_flows SET destinations = CAST(destinations AS text)`, `UPDATE ivr_menus SET flow_data = CAST(flow_data AS text)`)

	dir := t.TempDir()
	from := &Service{DB: src, Dir: filepath.Join(dir, "backups"), Roots: roots(dir)}
	e, err := from.RunExport(1, 1, false, false, pass)
	if err != nil || e.Status != "done" {
		t.Fatalf("export: %+v %v", e, err)
	}
	file, err := os.ReadFile(from.ExportPath(e))
	if err != nil {
		t.Fatal(err)
	}

	// The other server has rows of its own, so every id moves.
	dst = destinationsDB(t, "dst")
	run(t, dst, `INSERT INTO tenants (id, uuid, name, domain) VALUES (1, 'a', 'Existing', 'existing.example')`)
	create(t, dst,
		&models.FaxBox{ID: 7, TenantID: 1, Name: "Not ours", Enabled: true},
		&models.FaxBox{ID: 12, TenantID: 1, Name: "Not ours either", Enabled: true},
		&models.RingGroup{ID: 11, TenantID: 1, Extension: "600"},
		&models.Queue{ID: 13, TenantID: 1, Extension: "8000"},
		&models.TimeCondition{ID: 20, TenantID: 1, Extension: "7000"},
		&models.CallFlow{ID: 20, TenantID: 1, Extension: "7100"},
		&models.IVRMenu{ID: 20, TenantID: 1, Extension: "9000"},
		&models.Conference{ID: 20, TenantID: 1, Extension: "3000"},
		&models.Bridge{ID: 20, TenantID: &one, Extension: "4000"})
	to := &Service{DB: dst, Dir: filepath.Join(t.TempDir(), "backups")}
	imp := upload(t, to, file)
	d, err := to.openImport(imp, pass)
	if err != nil {
		t.Fatal(err)
	}
	defer d.close()
	p := d.preview()
	tenant, err = to.applyImport(dst, d, p)
	if err != nil || len(p.Conflicts) > 0 {
		t.Fatalf("import: %v %v", err, p.Conflicts)
	}
	return src, dst, tenant, *d.man.Tenant
}

// where a tenant's destinations lead: each place, and the number or fax
// box its calls reach.
func destinationsOf(t *testing.T, db *gorm.DB, tenant uint) (reached map[string]string, stored map[string]string) {
	t.Helper()
	reached, stored = map[string]string{}, map[string]string{}
	add := func(place, typ, target string) {
		stored[place] = typ + " " + target
		if typ == models.DestFaxBox {
			var boxes []models.FaxBox
			db.Where("tenant_id = ? AND enabled = ?", tenant, true).Find(&boxes)
			for _, b := range boxes {
				if a, ok := models.ResolveDestination(db, tenant, "d", typ, target); ok && a.Data == fmt.Sprintf("faxbox-%d XML d", b.ID) {
					reached[place] = b.Name
					return
				}
			}
			reached[place] = "no fax box"
			return
		}
		a, _ := models.ResolveDestination(db, tenant, "d", typ, target)
		reached[place] = a.App + " " + a.Data
	}
	find := func(out interface{}) {
		if err := db.Where("tenant_id = ?", tenant).Order("id").Find(out).Error; err != nil {
			t.Fatal(err)
		}
	}
	var numbers []models.Destination
	find(&numbers)
	for _, n := range numbers {
		add("number "+n.DestinationNumber, n.DestinationType, n.DestinationTarget)
	}
	var groups []models.RingGroup
	find(&groups)
	for _, g := range groups {
		add("group "+g.Name, g.TimeoutDestinationType, g.TimeoutDestination)
	}
	var queues []models.Queue
	find(&queues)
	for _, q := range queues {
		add("queue "+q.Name, q.ExitAction, q.ExitDestination)
	}
	var conds []models.TimeCondition
	find(&conds)
	for _, c := range conds {
		add("match", c.MatchDestType, c.MatchDestValue)
		add("no match", c.NoMatchDestType, c.NoMatchDestValue)
		add("holiday", c.HolidayDestType, c.HolidayDestValue)
	}
	var flows []models.CallFlow
	find(&flows)
	for _, f := range flows {
		for _, d := range f.Destinations {
			add("mode "+d.Label, d.DestType, d.DestValue)
		}
	}
	var menus []models.IVRMenu
	find(&menus)
	for _, m := range menus {
		for _, r := range models.IVRFlowDestinations(&m.FlowData) {
			add("flow "+r.Field, r.Type, r.Target)
		}
	}
	var opts []models.IVRMenuOption
	find(&opts)
	for _, o := range opts {
		add("key "+o.Digits, models.IVROptionDestType(o.Action), o.ActionParam)
	}
	return reached, stored
}

// After an import every destination reaches what it did before, whether it
// was stored as an id or as an extension number.
func TestImportDestinations(t *testing.T) {
	src, dst, tenant, _ := importDestinations(t)
	want, before := destinationsOf(t, src, 1)
	got, after := destinationsOf(t, dst, tenant)
	if len(want) != 35 {
		t.Fatalf("%d destinations on the source: %v", len(want), want)
	}
	for place, w := range want {
		if got[place] != w {
			t.Errorf("%s: reached %q, now %q (stored %q, now %q)", place, w, got[place], before[place], after[place])
		}
	}
	// Numbers stay as they were stored.
	for _, place := range []string{"number +15550101", "number +15550102", "number +15550103", "number +15550104", "number +15550105",
		"number +15550113", "group Night", "no match", "holiday", "mode Night", "flow node extension", "flow key 2 of gather", "key 2"} {
		if before[place] == "" || after[place] != before[place] {
			t.Errorf("%s: %q was changed to %q", place, before[place], after[place])
		}
	}
	// Queue 14 didn't exist; it must not become the queue that got the id.
	if got["number +15550113"] != "hangup UNALLOCATED_NUMBER" {
		t.Errorf("a queue that didn't exist is now %s", got["number +15550113"])
	}

	// The caller rules on a number, which are JSON.
	var front uint
	dst.Table("fax_boxes").Where("tenant_id = ? AND name = ?", tenant, "Front desk").Pluck("id", &front)
	var rules string
	dst.Table("destinations").Where("tenant_id = ? AND destination_number = ?", tenant, "+15550100").Pluck("caller_rules", &rules)
	if !strings.Contains(rules, fmt.Sprintf(`"destination_target":"%d"`, front)) || !strings.Contains(rules, `"destination_target":"12"`) ||
		!strings.Contains(rules, `"+1512*"`) {
		t.Errorf("caller rules: %s (fax box %d)", rules, front)
	}

	// A flow keeps what isn't a destination, and numbers stay numbers.
	var flow string
	dst.Table("ivr_menus").Where("tenant_id = ?", tenant).Pluck("flow_data", &flow)
	var hours uint
	dst.Table("time_conditions").Where("tenant_id = ?", tenant).Pluck("id", &hours)
	var rule models.DefaultOutboundRoute
	dst.Where("tenant_id = ?", tenant).First(&rule)
	if rule.DestTarget != strconv.Itoa(int(front)) || rule.TimeConditionID == nil || *rule.TimeConditionID != hours || len(rule.Tags) != 1 {
		t.Errorf("routing rule: %+v, fax box %d, hours %d", rule, front, hours)
	}
	for _, w := range []string{`"note":"kept"`, `"timeoutMs":1234567890123`, fmt.Sprintf(`"timeConditionId":%d`, hours)} {
		if !strings.Contains(flow, w) {
			t.Errorf("the flow has no %s: %s", w, flow)
		}
	}
}

// An extension number that is the id of another tenant's item must not put
// that item's name in the export.
func TestExportDestinationsNameNoOtherTenant(t *testing.T) {
	_, _, _, info := importDestinations(t)
	if len(info.SystemRefs) != 0 {
		t.Errorf("rows outside the tenant: %v", info.SystemRefs)
	}
}

// A type added to the registry has to be renumbered too, or be one that's
// never stored by id; and the columns have to be the ones in the database.
func TestDestinationTablesAreComplete(t *testing.T) {
	for _, d := range models.DestinationTypes() {
		byID := d.Type != models.DestExtension && (d.Target == models.DestTargetEntity || d.Target == models.DestTargetFaxBox)
		if got := destinationTables[d.Type] != ""; got != byID {
			t.Errorf("%s: in destinationTables %v, want %v", d.Type, got, byID)
		}
	}
	db := destinationsDB(t, "cols")
	for table, pairs := range destinationColumns {
		for _, p := range pairs {
			if !db.Migrator().HasColumn(table, p[0]) || !db.Migrator().HasColumn(table, p[1]) {
				t.Errorf("%s has no %v", table, p)
			}
		}
	}
	for table, l := range destinationLists {
		if !db.Migrator().HasColumn(table, l[0]) {
			t.Errorf("%s has no %s", table, l[0])
		}
	}
}

// What is off, has no number or doesn't exist, read as the server reads it.
func TestDestinationIDs(t *testing.T) {
	n := func(s string) json.Number { return json.Number(s) }
	d := newDestinationIDs(map[string][]map[string]interface{}{
		"fax_boxes": {{"id": n("1"), "extension": "", "enabled": false}, {"id": n("2"), "extension": "1", "enabled": true},
			{"id": n("3"), "extension": "50", "enabled": n("0")}},
		"queues": {{"id": n("1"), "extension": ""}, {"id": n("2"), "extension": "1"}, {"id": n("3"), "extension": ""}},
	})
	for _, c := range []struct {
		table, target string
		byID, want    bool
	}{
		{"fax_boxes", "1", false, false}, // box 1 is off, so box 2 answers by its number
		{"fax_boxes", "2", false, true},
		{"fax_boxes", "3", false, true}, // off, but nothing else it could be
		{"fax_boxes", "50", false, false},
		{"queues", "1", false, false}, // queue 1 has no number, queue 2 is number 1
		{"queues", "1", true, true},
		{"queues", "3", false, true},
		{"queues", "4", false, false},
		{"queues", "main", false, false},
		{"queues", "", false, false},
	} {
		if _, got := d.id(c.table, c.target, c.byID); got != c.want {
			t.Errorf("%s %q: an id %v, want %v", c.table, c.target, got, c.want)
		}
	}
}

func TestRenumberGreetings(t *testing.T) {
	r := map[string]interface{}{"steps": `[{"do":"ring"},{"do":"voicemail","greeting":"recording:7"},{"do":"voicemail","greeting":"greeting:7"},` +
		`{"do":"voicemail","greeting":"recording:9"},{"do":"voicemail","greeting":"standard"}]`}
	renumberGreetings(r, map[string]map[uint64]uint64{"media_files": {7: 70}, "greeting_scripts": {7: 71}})
	want := `[{"do":"ring"},{"do":"voicemail","greeting":"recording:70"},{"do":"voicemail","greeting":"greeting:71"},` +
		`{"do":"voicemail"},{"do":"voicemail","greeting":"standard"}]`
	if r["steps"] != want {
		t.Errorf("%v", r["steps"])
	}
}

func TestRenumberSkills(t *testing.T) {
	ids := map[string]map[uint64]uint64{"queue_skills": {7: 70}}
	r := map[string]interface{}{"caller_rules": `[{"name":"a","queue_skill_id":7},{"name":"b","queue_skill_id":9},{"name":"c","queue_skill_id":null}]`}
	renumberSkills("destinations", r, ids)
	if want := `[{"name":"a","queue_skill_id":70},{"name":"b","queue_skill_id":null},{"name":"c","queue_skill_id":null}]`; r["caller_rules"] != want {
		t.Errorf("%v", r["caller_rules"])
	}
	r = map[string]interface{}{"flow_data": `{"nodes":[{"config":{"queueSkillId":"7"}},{"config":{"options":[{"digit":"1","queueSkillId":7}]}}]}`}
	renumberSkills("ivr_menus", r, ids)
	if want := `{"nodes":[{"config":{"queueSkillId":70}},{"config":{"options":[{"digit":"1","queueSkillId":70}]}}]}`; r["flow_data"] != want {
		t.Errorf("%v", r["flow_data"])
	}
}

func TestRenumberConditions(t *testing.T) {
	r := map[string]interface{}{"conditions": `[{"type":"time_condition","op":"in","value":"7"},{"type":"number_list","op":"in","value":9},` +
		`{"type":"holiday_list","op":"in","value":"Office"},{"type":"caller_id","op":"equals","value":"7"}]`}
	renumberConditions(r, map[string]map[uint64]uint64{"time_conditions": {7: 70}})
	want := `[{"op":"in","type":"time_condition","value":"70"},{"op":"in","type":"number_list","value":"0"},` +
		`{"op":"in","type":"holiday_list","value":"Office"},{"op":"equals","type":"caller_id","value":"7"}]`
	if r["conditions"] != want {
		t.Errorf("%v", r["conditions"])
	}
}
