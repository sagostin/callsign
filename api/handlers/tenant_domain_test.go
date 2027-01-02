package handlers

import (
	"strings"
	"testing"
	"time"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/xmlcache"

	"github.com/gofiber/fiber/v2"
	"gorm.io/gorm"
)

func sysAdminApp(tenantID uint) *fiber.App {
	app := fiber.New()
	app.Use(func(c *fiber.Ctx) error {
		c.Locals("claims", &middleware.Claims{UserID: 1, Role: models.RoleSystemAdmin})
		c.Locals("role", models.RoleSystemAdmin)
		c.Locals("tenant_id", tenantID)
		return c.Next()
	})
	return app
}

// domainSaves are the two ways a system admin changes tenant 1's domain.
var domainSaves = map[string]string{"tenant form": "/tenants/1", "tenant settings": "/settings"}

func domainApp(h *Handler) *fiber.App {
	app := sysAdminApp(1)
	app.Put("/tenants/:id", h.UpdateTenant)
	app.Put("/settings", h.UpdateTenantSettings)
	return app
}

// domainFixture has two provisioned tenants with an extension and a queue
// with an agent each. Tenant 2 also has rows that name tenant 1's domain.
func domainFixture(t *testing.T) *gorm.DB {
	t.Helper()
	db := newTestDB(t, &models.TenantProfile{}, &models.Tenant{}, &models.Extension{}, &models.Dialplan{}, &models.DialplanDetail{},
		&models.ParkSlot{}, &models.FeatureCode{}, &models.ClassOfService{}, &models.Queue{}, &models.QueueAgent{}, &models.QueueSkill{}, &models.QueueSkillAgent{}, &models.CallRecord{},
		&models.Device{}, &models.ClientRegistration{}, &models.SettingValue{}, &models.ModuleState{}, &models.AppMigration{})
	make := func(v interface{}) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	for id, domain := range map[uint]string{1: "old.test", 2: "other.test"} {
		tn := models.Tenant{ID: id, Name: domain, Domain: domain, Enabled: true}
		make(&tn)
		if err := models.ProvisionTenant(db, &tn); err != nil {
			t.Fatal(err)
		}
		ext := models.Extension{TenantID: id, Extension: "1001", Domain: domain, UserContext: domain}
		make(&ext)
		q := models.Queue{TenantID: id, Name: "sales", Extension: "7001", Enabled: true}
		make(&q)
		make(&models.QueueAgent{TenantID: id, QueueID: q.ID, ExtensionID: ext.ID, AgentName: "1001@" + domain, Contact: "user/1001@" + domain})
		make(&models.CallRecord{TenantID: id, Context: domain, QueueName: "sales@" + domain})
	}
	one, two := uint(1), uint(2)
	make(&models.Dialplan{TenantID: &one, DialplanName: "From outside", DialplanContext: "public"})
	make(&models.Dialplan{TenantID: &one, DialplanName: "By hand", DialplanContext: "old.test", DialplanXML: "<extension><!-- old.test --></extension>"})
	make(&models.Extension{TenantID: 1, Extension: "1002", Domain: "old.test", UserContext: "lobby"})
	make(&models.Extension{TenantID: 1, Extension: "1003"})
	make(&models.Extension{TenantID: 2, Extension: "1002", Domain: "old.test", UserContext: "old.test"})
	make(&models.Dialplan{TenantID: &two, DialplanName: "Stray", DialplanContext: "old.test"})
	make(&models.ParkSlot{TenantID: 2, Domain: "old.test", SlotNumber: 50})
	make(&models.QueueAgent{TenantID: 2, QueueID: 99, AgentName: "1002@old.test", Contact: "user/1002@old.test"})
	return db
}

// tenantRows is everything of a tenant that could hold its domain.
func tenantRows(db *gorm.DB, tenantID uint) string {
	var out []string
	add := func(what string, cols ...string) {
		for _, c := range cols {
			var v []string
			db.Table(what).Where("tenant_id = ?", tenantID).Order("id").Pluck("COALESCE("+c+", '')", &v)
			out = append(out, what+"."+c+": "+strings.Join(v, "|"))
		}
	}
	add("extensions", "domain", "user_context")
	add("dialplans", "dialplan_context", "dialplan_xml")
	add("park_slots", "domain")
	add("queue_agents", "agent_name", "contact")
	add("call_records", "context", "queue_name")
	return strings.Join(out, "\n")
}

// A new SIP domain reached only the tenant's own row: its phones still placed
// calls in the old context, where there was no dial plan any more.
func TestTenantDomainChangeTakesItsCopiesAlong(t *testing.T) {
	for name, path := range domainSaves {
		t.Run(name, func(t *testing.T) {
			db := domainFixture(t)
			other := tenantRows(db, 2)
			h := &Handler{DB: db, XMLCache: xmlcache.New()}
			key := xmlcache.DirectoryKey("old.test", "1001")
			h.XMLCache.Set(key, "stale", time.Hour)

			// Saving without a new domain changes none of it.
			before := tenantRows(db, 1)
			app := domainApp(h)
			if st, raw := doJSON(t, app, "PUT", path, `{"name":"Renamed"}`); st != 200 {
				t.Fatalf("status %d: %s", st, raw)
			}
			if got := tenantRows(db, 1); got != before {
				t.Fatalf("a save without a new domain changed rows:\n%s", got)
			}

			h.XMLCache.Set(key, "stale", time.Hour)
			if st, raw := doJSON(t, app, "PUT", path, `{"domain":" New.Test "}`); st != 200 {
				t.Fatalf("status %d: %s", st, raw)
			}
			var tn models.Tenant
			db.First(&tn, 1)
			if tn.Domain != "new.test" {
				t.Fatalf("domain is %q", tn.Domain)
			}

			// Everything but old call records, what was written by hand and a
			// context that wasn't the domain.
			want := strings.ReplaceAll(before, "old.test", "new.test")
			want = strings.Replace(want, "<!-- new.test -->", "<!-- old.test -->", 1)
			want = strings.Replace(want, "call_records.context: new.test", "call_records.context: old.test", 1)
			want = strings.Replace(want, "sales@new.test", "sales@old.test", 1)
			if got := tenantRows(db, 1); got != want {
				t.Errorf("tenant's rows:\n%s\nwant:\n%s", got, want)
			}
			if got := tenantRows(db, 2); got != other {
				t.Errorf("another tenant's rows changed:\n%s\nwere:\n%s", got, other)
			}
			if _, ok := h.XMLCache.Get(key); ok {
				t.Error("the XML cache still has the old directory entry")
			}
		})
	}
}

// If the copies can't be changed, the tenant keeps its domain too.
func TestTenantDomainChangeIsAllOrNothing(t *testing.T) {
	for name, path := range domainSaves {
		t.Run(name, func(t *testing.T) {
			db := domainFixture(t)
			before := tenantRows(db, 1)
			if err := db.Exec(`CREATE TRIGGER stuck BEFORE UPDATE ON queue_agents BEGIN SELECT RAISE(ABORT, 'stuck'); END`).Error; err != nil {
				t.Fatal(err)
			}
			if st, raw := doJSON(t, domainApp(&Handler{DB: db}), "PUT", path, `{"domain":"new.test"}`); st != 500 {
				t.Errorf("status %d: %s", st, raw)
			}
			var tn models.Tenant
			db.First(&tn, 1)
			if tn.Domain != "old.test" || tenantRows(db, 1) != before {
				t.Errorf("half changed: domain %q, rows:\n%s", tn.Domain, tenantRows(db, 1))
			}
		})
	}
}

// The running switch knows queues and agents by domain too, and keeps
// directory entries of both.
func TestTenantDomainChangeReachesSwitch(t *testing.T) {
	for name, path := range domainSaves {
		t.Run(name, func(t *testing.T) {
			db := domainFixture(t)
			sw := &fakeCallcenter{
				queues: map[string]bool{"sales@old.test": true, "sales@other.test": true},
				tiers:  map[string]string{"sales@old.test|1001@old.test": "0|1", "sales@other.test|1001@other.test": "0|1"},
				agents: map[string]string{"1001@old.test": "Available", "1001@other.test": "Available"},
			}
			h := &Handler{DB: db, ESLManager: sw.connect(t)}
			if st, raw := doJSON(t, domainApp(h), "PUT", path, `{"domain":"new.test"}`); st != 200 {
				t.Fatalf("status %d: %s", st, raw)
			}
			sw.mu.Lock()
			defer sw.mu.Unlock()
			if len(sw.queues) != 2 || !sw.queues["sales@new.test"] || !sw.queues["sales@other.test"] {
				t.Errorf("queues %v", sw.queues)
			}
			if len(sw.tiers) != 2 || sw.tiers["sales@new.test|1001@new.test"] == "" || sw.tiers["sales@other.test|1001@other.test"] == "" {
				t.Errorf("tiers %v", sw.tiers)
			}
			if _, old := sw.agents["1001@old.test"]; old || len(sw.agents) != 2 {
				t.Errorf("agents %v", sw.agents)
			}
			sent := strings.Join(sw.sent, "\n")
			for _, w := range []string{"xml_flush_cache id 1001 old.test", "xml_flush_cache id 1001 new.test"} {
				if !strings.Contains(sent, w) {
					t.Errorf("%q not sent", w)
				}
			}
		})
	}
}
