package xmlcache

import (
	"testing"
	"time"
)

func TestCacheForgets(t *testing.T) {
	c := New()
	c.Set(DirectoryKey("a.test", "1001"), "one", time.Minute)
	c.Set(DirectoryKey("a.test", "1002"), "two", time.Minute)
	c.Set(DirectoryKey("b.test", "1001"), "theirs", time.Minute)
	c.Set(DialplanKey("a.test"), "old", -time.Second)
	if v, ok := c.Get(DirectoryKey("a.test", "1001")); !ok || v != "one" {
		t.Errorf("got %q %v", v, ok)
	}
	if _, ok := c.Get(DialplanKey("a.test")); ok {
		t.Error("an entry past its time is served")
	}
	if n := c.DeleteByPrefix(PrefixDirectory + "a.test:"); n != 2 {
		t.Errorf("dropped %d of a tenant's entries", n)
	}
	if _, ok := c.Get(DirectoryKey("b.test", "1001")); !ok {
		t.Error("another tenant's entry went too")
	}
	c.Flush()
	if s := c.Stats(); s["total_items"] != 0 {
		t.Errorf("after a flush: %v", s)
	}
}

func TestMatchPattern(t *testing.T) {
	for _, c := range []struct {
		pattern, key string
		want         bool
	}{
		{"*", "anything", true}, {"directory:*", "directory:a:1", true}, {"directory:*", "dialplan:a", false},
		{"*:1001", "directory:a:1001", true}, {"directory:*:1001", "directory:a:1002", false},
		{"d*:a:*", "directory:a:1", true}, {"d*:b:*", "directory:a:1", false}, {"dialplan:a", "dialplan:a.b", false},
	} {
		if got := matchPattern(c.pattern, c.key); got != c.want {
			t.Errorf("%q on %q: %v", c.pattern, c.key, got)
		}
	}
}
