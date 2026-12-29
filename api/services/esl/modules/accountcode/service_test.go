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
