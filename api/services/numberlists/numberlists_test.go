package numberlists

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"callsign/models"
	"callsign/utils/egress"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestParse(t *testing.T) {
	ca := models.CountryByCode("CA")
	show := func(es []models.NumberListEntry) string {
		var out []string
		for _, e := range es {
			out = append(out, fmt.Sprintf("%s/%d[%s]%s", e.Prefix, e.Length, strings.Join(e.Trunks, ","), e.Send))
		}
		return strings.Join(out, " ")
	}
	for name, c := range map[string]struct{ in, want string }{
		"plain":     {"236338XXXX\n\n# note\n604555\r\n", "+1236338/11[] +1604555/0[]"},
		"csv":       {"number,trunks,send\n236338XXXX,A;B,XXXXXXXXXX\n", "+1236338/11[A,B]XXXXXXXXXX"},
		"columns":   {"send,area,prefix,trunk\n,Burnaby,236338,A\n", "+1236338/0[A]"},
		"no header": {"236338XXXX,A|B\n", "+1236338/11[A,B]"},
		"BOM":       {"\ufeffnumber\n236338\n", "+1236338/0[]"},
		"json":      {`[236338, "604555XXXX", {"number":"250", "trunks":["A","B"], "send":"1XXXXXXXXXX"}, {"number":778,"trunks":"A;B"}]`, "+1236338/0[] +1604555/11[] +1250/0[A,B]1XXXXXXXXXX +1778/0[A,B]"},
		"object":    {`{"updated":"x","numbers":["236338"]}`, "+1236338/0[]"},
		"twice":     {"236338,A\n236338,B\n", "+1236338/0[A]"},
		"dial plan": {"1798577675583\n0001\nPlan_X\nPattern_236338XXXX,236338XXXX,itsp.ONE:XXXXXXXXXX,itsp.TWO:XXXXXXXXXX\nRETURN,XXXXXXXXXX,-return:0000XXXXXXXXXX\n",
			"+1236338/11[ONE,TWO]XXXXXXXXXX"},
	} {
		es, err := Parse(ca, []byte(c.in))
		if err != nil || show(es) != c.want {
			t.Errorf("%s: %s %v", name, show(es), err)
		}
	}
	for name, c := range map[string]struct{ in, want string }{
		"empty":          {" \n", "empty"},
		"web page":       {"<html>sign in</html>", "web page"},
		"no numbers":     {`{"numbers":[]}`, "no numbers"},
		"error answer":   {`{"error":"nope"}`, "no numbers"},
		"one bad line":   {"236338\nBurnaby\n604555\n", "Line 2"},
		"no column":      {"area,code\n236,338\n", "number"},
		"bad json":       {`[236338,`, "valid JSON"},
		"bad item":       {`["236338", true]`, "Number 2"},
		"bad send":       {"236338,A,911\n", "Line 1"},
		"differing send": {"Pattern_1,236338XXXX,a.ONE:XXXXXXXXXX,a.TWO:1XXXXXXXXXX", "differently"},
	} {
		if _, err := Parse(ca, []byte(c.in)); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestRefresh(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:refresh?mode=memory&cache=private"), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.NumberList{}, &models.NumberListEntry{}, &models.Tenant{}); err != nil {
		t.Fatal(err)
	}
	if err := egress.SetAllowedCIDRs([]string{"127.0.0.1"}); err != nil {
		t.Fatal(err)
	}
	defer egress.SetAllowedCIDRs(nil)
	body, status, etag, asked, key := "", 200, "", 0, ""
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked++
		key = r.Header.Get("X-Key")
		if r.URL.Path == "/away" {
			http.Redirect(w, r, "http://localhost.example/", http.StatusFound)
			return
		}
		if etag != "" && r.Header.Get("If-None-Match") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
		w.Header().Set("ETag", etag)
		w.WriteHeader(status)
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	lines := func(n int) string {
		var b strings.Builder
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "604%03d\n", 200+i)
		}
		return b.String()
	}
	l := &models.NumberList{Name: "l", Country: "CA", SourceURL: srv.URL + "/list?token=s3cret", EveryMinutes: 60, HeaderName: "X-Key", HeaderEnc: models.SealSecret("k1")}
	db.Create(l)
	stored := func() (n int64) {
		db.Model(&models.NumberListEntry{}).Where("list_id = ?", l.ID).Count(&n)
		return n
	}
	ctx := context.Background()
	body, etag = lines(20), `"a"`
	if changed, err := Refresh(ctx, db, l, false); err != nil || !changed || stored() != 20 || l.LastError != "" || key != "k1" {
		t.Fatalf("first: %v %v %d", changed, err, stored())
	}
	if changed, err := Refresh(ctx, db, l, false); err != nil || changed || stored() != 20 {
		t.Errorf("not modified: %v %v", changed, err)
	}
	etag = ""
	for name, set := range map[string]func(){
		"an error":   func() { status, body = 500, lines(20) },
		"empty":      func() { status, body = 200, "" },
		"a bad line": func() { status, body = 200, lines(20)+"oops\n" },
		"shrunk":     func() { status, body = 200, lines(5) },
	} {
		set()
		changed, err := Refresh(ctx, db, l, false)
		if err == nil || changed || stored() != 20 || l.LastError == "" || l.Entries != 20 || (l.Shrunk == 5) != (name == "shrunk") {
			t.Errorf("%s: %v %v, %d kept, shrunk %d", name, changed, err, stored(), l.Shrunk)
		}
		if strings.Contains(l.LastError, "s3cret") || time.Until(*l.NextCheckAt) > retryAfter {
			t.Errorf("%s: %q, next in %v", name, l.LastError, time.Until(*l.NextCheckAt))
		}
	}
	status, body = 200, lines(5)
	if _, err := Refresh(ctx, db, l, true); err != nil || stored() != 5 || l.Shrunk != 0 {
		t.Errorf("accepted: %v %d", err, stored())
	}
	away := *l
	away.SourceURL = srv.URL + "/away"
	if _, _, _, err := fetch(ctx, &away); err == nil || !strings.Contains(err.Error(), "another site") {
		t.Errorf("sent on elsewhere: %v", err)
	}

	// The worker takes what's due, and not a switched-off tenant's.
	off := models.Tenant{Name: "off", Domain: "off.test"}
	db.Create(&off)
	db.Model(&off).Update("enabled", false)
	past, later := time.Now().Add(-time.Minute), time.Now().Add(time.Hour)
	db.Model(l).UpdateColumn("next_check_at", past)
	db.Create(&models.NumberList{Name: "x", TenantID: &off.ID, SourceURL: srv.URL, EveryMinutes: 60, NextCheckAt: &past})
	db.Create(&models.NumberList{Name: "later", SourceURL: srv.URL, EveryMinutes: 60, NextCheckAt: &later})
	body, asked = lines(6), 0
	told := 0
	w := &Worker{DB: db, Changed: func() { told++ }}
	w.Tick(ctx)
	w.Tick(ctx)
	if asked != 1 || told != 1 || stored() != 6 {
		t.Errorf("worker: asked %d, told %d, %d numbers", asked, told, stored())
	}

	// Nothing on the server's own network.
	egress.SetAllowedCIDRs(nil)
	if _, err := Refresh(ctx, db, l, false); err == nil || stored() != 6 {
		t.Errorf("a private address: %v", err)
	}
}
