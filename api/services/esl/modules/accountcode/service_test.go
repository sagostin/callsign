package accountcode

import (
	"testing"
	"time"
)

func TestGuesses(t *testing.T) {
	now := time.Now()
	g := newGuesses()
	g.now = func() time.Time { return now }
	for i := 0; i < maxGuesses; i++ {
		if g.locked("1|1001") {
			t.Fatalf("locked after %d", i)
		}
		g.add("1|1001")
	}
	if !g.locked("1|1001") || g.locked("2|1001") {
		t.Error("the tenth wrong code locks that tenant's extension, and no other")
	}
	now = now.Add(guessWindow)
	if g.locked("1|1001") || len(g.at) != 0 {
		t.Error("still locked, or kept, after the window")
	}
	g.add("1|1001")
	if g.clear("1|1001"); len(g.at) != 0 {
		t.Error("a right code clears the count")
	}
}

func TestAnyCodeOf(t *testing.T) {
	if a := anyCodeOf("4-8"); a == nil || a.Takes("123") || !a.Takes("1234") || !a.Takes("12345678") || a.Takes("123456789") {
		t.Errorf("%+v", a)
	}
	for _, v := range []string{"", "x", "0-4", "8-4", "1-99", "4"} {
		if anyCodeOf(v) != nil {
			t.Errorf("%q taken", v)
		}
	}
}
