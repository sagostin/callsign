package models

import (
	"fmt"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func profileCallsDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(t.TempDir()+"/t.db"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&Tenant{}, &Extension{}, &ExtensionProfile{}, &ClassOfService{}, &AppMigration{}, &AccountCode{}); err != nil {
		t.Fatal(err)
	}
	return db
}

// Profiles with the old switches allow exactly the same calls once they
// name a class of service instead, and the same again as the extensions'
// own when the profile is deleted.
func TestConvertedProfilesAllowTheSame(t *testing.T) {
	db := profileCallsDB(t)
	r := rand.New(rand.NewSource(4))
	tolls := []string{"", "none", "local,domestic", TollNoInternational, "local,premium"}
	classes := map[uint]ClassOfService{}
	for tenant := uint(1); tenant <= 6; tenant++ {
		db.Create(&Tenant{ID: tenant, Name: fmt.Sprint(tenant), Domain: fmt.Sprint(tenant, ".test")})
		var own []uint
		for i := range r.Intn(4) { // some with the keys the standard ones use
			c := ClassOfService{TenantID: tenant, Key: []string{"national", "every_call", "x"}[i], Name: "C", TollAllow: tolls[r.Intn(len(tolls))], Tags: [][]string{{}, {"vip"}}[r.Intn(2)]}
			db.Create(&c)
			classes[c.ID] = c
			own = append(own, c.ID)
		}
		for range 5 {
			p := ExtensionProfile{TenantID: tenant, Name: "P", Permissions: ExtensionPermissions{Portal: true}}
			// Both missing is how a profile saved without permissions reads.
			p.Permissions.OldOutbound, p.Permissions.OldInternational = boolp(r.Intn(3) > 0), boolp(r.Intn(2) > 0)
			db.Create(&p)
			for range 4 {
				e := Extension{TenantID: tenant, Extension: "x", ProfileID: &p.ID, TollAllow: tolls[r.Intn(len(tolls))], Tags: []string{"own"}}
				if len(own) > 0 && r.Intn(2) == 0 {
					e.ClassOfServiceID = &own[r.Intn(len(own))]
				}
				db.Create(&e)
			}
		}
	}
	// The rule as it was: the extension's class, or its profile's switches.
	want := map[uint]string{}
	var exts []Extension
	db.Find(&exts)
	for _, e := range exts {
		var p ExtensionProfile
		db.First(&p, *e.ProfileID)
		toll, tags := "", []string{"own"}
		switch out, intl := *p.Permissions.OldOutbound, *p.Permissions.OldInternational; {
		case !out:
			toll = "none"
		case !intl:
			toll = "local,domestic,emergency"
		}
		if e.ClassOfServiceID != nil {
			toll, tags = classes[*e.ClassOfServiceID].TollAllow, append(tags, classes[*e.ClassOfServiceID].Tags...)
		}
		want[e.ID] = toll + "|" + strings.Join(tags, ",")
	}
	check := func(when string) {
		t.Helper()
		var now []Extension
		db.Find(&now)
		for _, e := range now {
			p := EffectivePermissionsOf(db, &e)
			if got := p.TollAllow + "|" + strings.Join(p.Tags, ","); got != want[e.ID] || !p.Portal {
				t.Errorf("%s: extension %d (class %v, own %q) may call %q, before %q", when, e.ID, e.ClassOfServiceID, e.TollAllow, got, want[e.ID])
			}
		}
	}
	if len(want) != 120 {
		t.Fatal(len(want))
	}
	check("before converting")
	for range 2 { // the second time finds nothing to do
		if err := MigrateClassesOfService(db); err != nil {
			t.Fatal(err)
		}
		check("converted")
	}
	var profiles []ExtensionProfile
	db.Find(&profiles)
	for _, p := range profiles {
		if p.Permissions.oldTollAllow() != nil || p.ClassOfServiceID == nil || !p.Permissions.Portal {
			t.Errorf("not converted: %+v", p)
		}
	}
	var n, distinct int64
	db.Model(&ClassOfService{}).Count(&n)
	db.Raw("SELECT count(*) FROM (SELECT DISTINCT tenant_id, key FROM classes_of_service) x").Scan(&distinct)
	if n != distinct || n > 6*6 {
		t.Errorf("%d classes, %d keys", n, distinct)
	}
	for i := range profiles {
		if err := KeepProfileSettings(db, &profiles[i]); err != nil {
			t.Fatal(err)
		}
	}
	db.Model(&Extension{}).Where("profile_id IS NOT NULL").Count(&n)
	if n != 0 {
		t.Errorf("%d still have a profile", n)
	}
	check("profile deleted")
}

func TestProfileClassAndTags(t *testing.T) {
	db := profileCallsDB(t)
	db.Create(&Tenant{ID: 1, Name: "A", Domain: "a.test"})
	if err := AddStandardClasses(db, 1); err != nil {
		t.Fatal(err)
	}
	inside, err := ClassOfServiceByKey(db, 1, "internal_only")
	if err != nil {
		t.Fatal(err)
	}
	sales := ClassOfService{TenantID: 1, Key: "sales", Name: "Sales", TollAllow: "local,premium", Tags: []string{"abroad"}}
	db.Create(&sales)
	p := ExtensionProfile{TenantID: 1, Name: "Sales", ClassOfServiceID: &sales.ID, Tags: []string{"sales", "own"}}
	db.Create(&p)
	e := Extension{TenantID: 1, Extension: "1001", ProfileID: &p.ID, TollAllow: "local", Tags: []string{"own"}}
	db.Create(&e)
	is := func(what, toll, tags string) {
		t.Helper()
		if got := EffectivePermissionsOf(db, &e); got.TollAllow != toll || JoinTags(got.Tags) != tags {
			t.Errorf("%s: %q %v", what, got.TollAllow, got.Tags)
		}
	}
	is("the profile's class", "local,premium", "own,abroad,sales")
	e.ClassOfServiceID = &inside.ID
	is("its own class", "none", "own,sales")
	e.ClassOfServiceID = nil
	db.Model(&p).Update("class_of_service_id", nil)
	is("the profile leaves it", "local", "own,sales")
	db.Model(&p).Update("class_of_service_id", 99)
	is("a class that's gone", "none", "own,sales")

	if e.HasAnyTag([]string{"sales"}) {
		t.Error("a profile's tag must not put an extension in an API key's reach")
	}
	tags, err := TenantTags(db, 1)
	if err != nil || !slices.Equal(tags, []string{"abroad", "own", "sales"}) {
		t.Errorf("tags in use: %v %v", tags, err)
	}

	// Leaving out what couldn't be converted would let it call anywhere.
	db.Model(&p).Update("class_of_service_id", nil)
	db.Exec(`UPDATE extension_profiles SET permissions = '{"outbound":false,"international":true}'`)
	is("not converted", "none", "own,sales")
}
