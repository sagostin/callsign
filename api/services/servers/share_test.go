package servers

import (
	"callsign/models"
	"errors"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
)

func sharingMember(t *testing.T, db *gorm.DB, name string, at *time.Time) *Member {
	t.Helper()
	m := member(db, name, at)
	if err := m.Share(name+".test:8090", nil, true); err != nil {
		t.Fatal(err)
	}
	return m
}

func leads(t *testing.T, db *gorm.DB) (who string) {
	t.Helper()
	all, err := List(db)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range all {
		if s.Leads {
			who += s.Name
		}
	}
	return who
}

func TestSeveralShareTheLoad(t *testing.T) {
	db, now := open(t), time.Now()
	if err := db.AutoMigrate(&models.Tenant{}, &models.TenantCopy{}, &models.Extension{}, &models.Gateway{}, &models.Backup{}, &models.TenantExport{}, &models.TenantImport{}); err != nil {
		t.Fatal(err)
	}
	// Tenants from when a worked alone.
	alone := member(db, "a", &now)
	if why := try(t, alone); why != "" {
		t.Fatal(why)
	}
	db.Create(&models.Tenant{ID: 1, Domain: "one.test"})
	db.Create(&models.Tenant{ID: 2, Domain: "two.test"})

	a, b := sharingMember(t, db, "a", &now), sharingMember(t, db, "b", &now)
	if why := try(t, b); !strings.Contains(why, "a works alone") {
		t.Fatalf("b joined one that works alone: %q", why)
	}
	alone.Release()
	if why := try(t, b); !strings.Contains(why, "tenants are on a") {
		t.Fatalf("b took a's tenants: %q", why)
	}
	if why := try(t, a); why != "" {
		t.Fatal(why)
	}
	if why := try(t, b); !strings.Contains(why, "tenants are on a") {
		t.Fatalf("b didn't wait for a to put its name on them: %q", why)
	}
	if err := a.Adopt(); err != nil {
		t.Fatal(err)
	}
	if why := try(t, b); why != "" {
		t.Fatal(why)
	}
	if !a.Leading() || b.Leading() || leads(t, db) != "a" {
		t.Fatal("a should lead, alone")
	}
	if got := states(t, db); got["a"] != "working" || got["b"] != "working" {
		t.Fatal(got)
	}
	// Each says where its switch takes calls.
	status := "SIP-IP           \t127.0.0.1\nBIND-URL         \tsip:mod_sofia@127.0.0.1:1;maddr=127.0.0.1\n"
	for sip, want := range map[string]string{"": "127.0.0.1:1", "192.0.2.9": "192.0.2.9:1", "192.0.2.9:5090": "192.0.2.9:5090"} {
		if err := b.publishSIP(status, sip); err != nil {
			t.Fatal(err)
		}
		peers, ok := a.callPeers(t.Context())
		if p := peers["b"]; !ok || len(peers) != 1 || p.Address != want || p.Open {
			t.Fatalf("%q: %+v %v", sip, peers, ok)
		}
	}
	var homes []string
	db.Model(&models.Tenant{}).Order("id").Pluck("server", &homes)
	if len(homes) != 2 || homes[0] != "a" || homes[1] != "a" {
		t.Fatal(homes)
	}

	// One without SERVER_ADDRESS doesn't work beside them, nor a second a.
	if why := try(t, member(db, "c", &now)); why != errAlone.Error() {
		t.Fatalf("%q", why)
	}
	if why := try(t, sharingMember(t, db, "a", &now)); !strings.Contains(why, `called "a" works already`) {
		t.Fatalf("%q", why)
	}

	if o := b.Others(); len(o) != 1 || o["a"] != "a.test:8090" {
		t.Fatal(o)
	}
	db.Create(&models.Extension{TenantID: 1, Extension: "101"})
	if got := a.Roomiest(); got != "b" {
		t.Fatalf("the one with fewer extensions is b, not %s", got)
	}
	if err := Forget(db, "a"); !errors.Is(err, ErrInUse) {
		t.Fatal(err)
	}

	// A change is heard by the other, not by the one that made it.
	a.Changed()
	for _, m := range []*Member{a, b} {
		if err := m.renew(); err != nil {
			t.Fatal(err)
		}
	}
	if len(a.shared.changed) != 0 || len(b.shared.changed) != 1 {
		t.Fatal(len(a.shared.changed), len(b.shared.changed))
	}
	<-b.shared.changed

	// a is lost. b has no copy of the shared files yet, so it doesn't lead.
	now = now.Add(Lease + time.Second)
	if err := b.renew(); err != nil || b.Leading() {
		t.Fatal(err, "b leads without the shared files")
	}
	if _, ok := b.Address("a"); ok {
		t.Fatal("a doesn't run")
	}
	b.shared.ready = true
	if err := b.renew(); err != nil || !b.Leading() || leads(t, db) != "b" {
		t.Fatal(err, "b should lead")
	}
	// The list goes by the real clock.
	db.Model(&models.Server{}).Where("name = ?", "a").Update("last_seen", time.Now().Add(-time.Minute))
	if err := Forget(db, "a"); !errors.Is(err, ErrHasTenants) {
		t.Fatal(err)
	}

	// a comes back beside it.
	again := sharingMember(t, db, "a", &now)
	if why := try(t, again); why != "" || again.Leading() {
		t.Fatal(why)
	}
	if err := a.renew(); !errors.Is(err, ErrLost) {
		t.Fatalf("the old run of a goes on: %v", err)
	}

	// b stops: a may take over at once when it has the files.
	b.Release()
	again.shared.ready = true
	if err := again.renew(); err != nil || !again.Leading() {
		t.Fatal(err)
	}
	if got := states(t, db); got["b"] != "stopped" {
		t.Fatal(got)
	}
}

// Cut off from the database, a server stops leading before another may start.
func TestLeadingEndsByItself(t *testing.T) {
	db, now := open(t), time.Now()
	a := sharingMember(t, db, "a", &now)
	if why := try(t, a); why != "" || !a.Leading() {
		t.Fatal(why)
	}
	a.shared.led = time.Now().Add(-Lease)
	if a.Leading() {
		t.Fatal("still leads")
	}
	if alone := member(db, "x", &now); !alone.Leading() {
		t.Fatal("one that works alone always leads")
	}
}
