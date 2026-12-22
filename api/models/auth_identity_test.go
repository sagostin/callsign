package models

import "testing"

func TestAuthenticatedExtension(t *testing.T) {
	f := newEndpointsFixture(t, "authident")
	db := f.db
	alias := Extension{TenantID: f.tenant.ID, Extension: "1003", NumberAlias: "203", Domain: "a.test", Password: "x", Enabled: true}
	db.Create(&alias)
	// Reception's first line is 1001; its second line (1002) isn't "own".
	reception := f.reception.RegistrationUser

	cases := []struct {
		user, want string
	}{
		{"1001", "1001"},
		{"203", "1003"},                // signed in by number alias
		{reception, "1001"},            // device: first line only
		{f.spare.RegistrationUser, ""}, // device with no lines
		{"d_001565000003", ""},         // another tenant's device
		{"web_1001_aa", "1001"},
		{"app_1001_bb", "1001"},
		{"9999", ""},
		{"", ""},
	}
	for _, c := range cases {
		if got := AuthenticatedExtension(db, f.tenant.ID, c.user); got != c.want {
			t.Errorf("AuthenticatedExtension(%q) = %q, want %q", c.user, got, c.want)
		}
	}

	// Apps stop counting when the extension may no longer use them.
	off := false
	db.Model(&f.ext1).Update("softphone_enabled", &off)
	if got := AuthenticatedExtension(db, f.tenant.ID, "web_1001_aa"); got != "" {
		t.Errorf("app of an extension with softphones off = %q, want \"\"", got)
	}

	// A disabled extension isn't anyone's.
	db.Model(&f.ext2).Update("enabled", false)
	if got := AuthenticatedExtension(db, f.tenant.ID, "1002"); got != "" {
		t.Errorf("disabled extension = %q, want \"\"", got)
	}
}

func TestAuthenticatedExtensionForCall(t *testing.T) {
	f := newEndpointsFixture(t, "authidentcall")
	db := f.db
	if got := AuthenticatedExtensionForCall(db, "a.test", "1001", "a.test"); got != "1001" {
		t.Errorf("same realm = %q, want 1001", got)
	}
	if got := AuthenticatedExtensionForCall(db, "a.test", "1001", ""); got != "1001" {
		t.Errorf("no realm = %q, want 1001", got)
	}
	// Authenticated in tenant B's realm, call in tenant A's domain.
	if got := AuthenticatedExtensionForCall(db, "a.test", "1001", "b.test"); got != "" {
		t.Errorf("foreign realm = %q, want \"\"", got)
	}
	if got := AuthenticatedExtensionForCall(db, "nope.test", "1001", ""); got != "" {
		t.Errorf("unknown domain = %q, want \"\"", got)
	}
}
