package middleware

import "testing"

func TestLookingAtTheBellIsNotAudited(t *testing.T) {
	for path, want := range map[string]bool{"/api/bell/seen": true, "/api/system/bell/seen": true, "/api/extensions": false, "/api/system/settings": false} {
		if got := shouldSkipAudit(path); got != want {
			t.Errorf("%s skipped: %v, want %v", path, got, want)
		}
	}
}
