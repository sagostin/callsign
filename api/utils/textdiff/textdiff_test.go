package textdiff

import "testing"

func TestDiff(t *testing.T) {
	r := Diff("a", "one\ntwo\nthree\nfour\n", "b", "one\n2\nthree\nfour\nfive\n", 1)
	if r.Added != 2 || r.Removed != 1 || r.Identical {
		t.Fatalf("got +%d -%d", r.Added, r.Removed)
	}
	want := "--- a\n+++ b\n@@ -1,4 +1,5 @@\n one\n-two\n+2\n three\n four\n+five\n"
	if r.Unified != want {
		t.Errorf("unified:\n%s\nwant:\n%s", r.Unified, want)
	}
	if len(r.Hunks) != 1 || r.Hunks[0].Lines[2].Kind != "add" || r.Hunks[0].Lines[2].New != 2 {
		t.Errorf("hunks = %+v", r.Hunks)
	}
	if same := Diff("a", "x\n", "b", "x", 3); !same.Identical || same.Unified != "" {
		t.Errorf("trailing newline should not count as a change")
	}
	if full := Diff("a", "1\n2\n3\n4\n5\n6\n7\n8\n9\n", "b", "1\n2\n3\n4\nX\n6\n7\n8\n9\n", -1); len(full.Hunks[0].Lines) != 10 {
		t.Errorf("context -1 should keep every line, got %d", len(full.Hunks[0].Lines))
	}
}
