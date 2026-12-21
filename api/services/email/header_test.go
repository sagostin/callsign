package email

import (
	"strings"
	"testing"
)

func TestHeaderSafeBlocksInjection(t *testing.T) {
	got := headerSafe("New Voicemail from Eve\r\nBcc: victim@example.test (5551234)")
	if strings.ContainsAny(got, "\r\n") {
		t.Fatalf("header still contains a line break: %q", got)
	}
	if got := headerSafe("Plain subject"); got != "Plain subject" {
		t.Fatalf("ASCII subject changed: %q", got)
	}
	if got := headerSafe("José"); !strings.HasPrefix(got, "=?utf-8?q?") {
		t.Fatalf("non-ASCII not encoded: %q", got)
	}
}
