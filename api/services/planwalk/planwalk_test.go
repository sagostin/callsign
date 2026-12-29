package planwalk

import (
	"strings"
	"testing"
	"time"
)

func exts(t *testing.T, src string) []Extension {
	t.Helper()
	e, err := Parse(src)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func call(number string) *Call {
	return &Call{Fields: map[string]string{"destination_number": number, "context": "a.test"}, Vars: map[string]string{}, At: time.Date(2026, 12, 29, 10, 0, 0, 0, time.UTC)}
}

func TestHuntFollowsTheSwitch(t *testing.T) {
	plan := exts(t, `<?xml version="1.0"?><document><section><context name="a.test">
<!-- note -->
<extension name="sets" continue="true"><condition field="destination_number" expression="^(\d+)$">
  <action application="set" data="late=$1"/><action application="set" data="now=$1" inline="true"/></condition></extension>
<extension name="sees-late"><condition field="${late}" expression="^.+$"><action application="hangup"/></condition></extension>
<extension name="sees-now" continue="true"><condition field="${now}" expression="^600$"><action application="set" data="ok=1"/></condition></extension>
<extension name="never" continue="true">
  <condition field="destination_number" expression="^999$" break="never"><action application="set" data="x=1"/></condition>
  <condition field="destination_number" expression="^6"><action application="set" data="y=${now}"/></condition></extension>
<extension name="on-true" continue="true">
  <condition field="destination_number" expression="^600$" break="on-true"><action application="set" data="first=1"/></condition>
  <condition field="destination_number" expression="."><action application="hangup"/></condition></extension>
<extension name="anti"><condition field="${nothing}" expression="^yes$"><anti-action application="transfer" data="1001 XML b.test"/></condition></extension>
<extension name="after"><condition field="destination_number" expression="."/></extension>
</context></section></document>`)
	c := call("600")
	steps := c.Hunt(plan)
	var got []string
	for i, s := range steps {
		got = append(got, plan[i].Name+"="+string(s.Result))
	}
	want := "sets=yes sees-late=no sees-now=yes never=yes on-true=yes anti=yes"
	if strings.Join(got, " ") != want {
		t.Errorf("got  %v\nwant %s", got, want)
	}
	end := c.Run(steps)
	if end.Kind != Transferred || end.Number != "1001" || end.Context != "b.test" || end.Step != 5 {
		t.Errorf("end %+v", end)
	}
	if c.Vars["late"] != "600" || c.Vars["y"] != "600" || c.Vars["first"] != "1" || c.Vars["x"] != "" {
		t.Errorf("vars %v", c.Vars)
	}
}

func TestRunStopsWhereTheCallDoes(t *testing.T) {
	run := func(actions string) End {
		c := call("1")
		return c.Run(c.Hunt(exts(t, `<extension name="x"><condition>`+actions+`</condition></extension>`)))
	}
	for actions, want := range map[string]EndKind{
		`<action application="set" data="a=1"/>`:                                             RanOut,
		`<action application="answer"/><action application="hangup" data="USER_BUSY"/>`:      Refused,
		`<action application="respond" data="404 Not Found"/>`:                               Refused,
		`<action application="socket" data="127.0.0.1:9001 async full"/>`:                    HandledBy,
		`<action application="bridge" data="user/1"/><action application="hangup"/>`:         Bridged,
		`<action application="conference" data="x"/>`:                                        Runs,
		`<action application="transfer" data="-bleg 1 XML a.test"/>`:                         Runs,
		`<action application="set" data="n=7"/><action application="transfer" data="${n}"/>`: Transferred,
	} {
		if end := run(actions); end.Kind != want {
			t.Errorf("%s: %+v", actions, end)
		} else if want == Transferred && (end.Number != "7" || end.Context != "a.test") {
			t.Errorf("transfer %+v", end)
		}
	}
}

func TestPartlyMatchedStepsStillAct(t *testing.T) {
	c := call("600")
	steps := c.Hunt(exts(t, `<extension name="x"><condition field="destination_number" expression="^600$"><action application="set" data="a=1"/></condition>
<condition field="destination_number" expression="^7"><action application="hangup"/></condition></extension>
<extension name="y"><condition><action application="answer"/></condition></extension>`))
	c.Run(steps)
	if len(steps) != 2 || steps[0].Result != No || !steps[0].Partly() || steps[1].Partly() || c.Vars["a"] != "1" {
		t.Errorf("%+v %v", steps, c.Vars)
	}
}

func TestWhatCantBeKnown(t *testing.T) {
	for _, src := range []string{
		`<condition field="${db(select/x)}" expression="^1$"/>`,
		`<condition field="destination_number" expression="^\d(?!9)"/>`,
		`<condition regex="any"><regex field="destination_number" expression="1"/></condition>`,
		`<condition><condition field="destination_number" expression="1"/></condition>`,
		`<condition week="3"/>`,
	} {
		c := call("1")
		if s := c.Hunt(exts(t, `<extension name="x">`+src+`</extension>`)); s[0].Result != Unknown || s[0].Checks[0].Wanted == "" {
			t.Errorf("%s: %+v", src, s)
		}
	}
	c := call("1")
	c.Patterns = map[string]func(string) bool{`^\d(?!9)`: func(s string) bool { return s != "9" }}
	c.Func = func(name, args string) (string, bool) { return "true", name == "user_exists" && args == "id 1 a.test" }
	s := c.Hunt(exts(t, `<extension name="x"><condition field="destination_number" expression="^\d(?!9)"/>
<condition field="${user_exists id ${destination_number} a.test}" expression="^true$"/></extension>`))
	if s[0].Result != Yes {
		t.Errorf("%+v", s)
	}
	if out, ok := c.Expand("a ${db(x)} ${destination_number} ${none}."); ok || out != "a ${db(x)} 1 ." {
		t.Errorf("%q %v", out, ok)
	}
}

func TestLookaheads(t *testing.T) {
	for _, c := range []struct {
		expr, yes, no string
	}{
		{`^(?!none$)`, " none1 all", "none"},
		{`^(?!.*\b(all|international)\b).+$`, "none domestic,premium internationally", "all domestic,international"},
		{`^(?:(?:\+|011)4420$|(?!\d{4}$)4420$|(?=\d{4}$)442[0|)]$)`, "+4420 0114420 4420", "442| 4421 +4421 x+4420"},
		{`^(?:(?!9)1)|^(?:22$)`, "1 12 22", "9 221 3"},
	} {
		f := lookahead(c.expr)
		if f == nil {
			t.Fatal(c.expr)
		}
		for _, v := range strings.Split(c.yes, " ") {
			if !f(v) {
				t.Errorf("%s doesn't match %q", c.expr, v)
			}
		}
		for _, v := range strings.Split(c.no, " ") {
			if f(v) {
				t.Errorf("%s matches %q", c.expr, v)
			}
		}
	}
	for _, expr := range []string{`(?!1)2`, `^1(?!2)`, `^(?<=1)2`, `^(1|(?!2)3)`} {
		if lookahead(expr) != nil {
			t.Errorf("%s was read", expr)
		}
	}
}

func TestTimes(t *testing.T) {
	// Tuesday 10:00 UTC, 05:00 in New York.
	for attrs, want := range map[string]Result{
		`wday="2-6"`: Yes, `wday="mon-fri"`: Yes, `wday="1,7"`: No, `wday="2,3"`: Yes,
		`time-of-day="09:00-10:00"`: Yes, `time-of-day="10:01-12:00"`: No, `wday="3" time-of-day="08:00-09:00"`: No,
		`time-of-day="22:00-06:00"`: Unknown, `date-time="2026-12-29 00:00:00~2026-12-29 23:59:59"`: Yes,
		`date-time="2026-12-25 00:00:00~2026-12-25 23:59:59"`: No, `hour="10"`: Yes, `mon="12" mday="1-15"`: No,
	} {
		c := call("1")
		if s := c.Hunt(exts(t, `<extension name="x"><condition `+attrs+`/></extension>`)); s[0].Result != want {
			t.Errorf("%s: %s", attrs, s[0].Result)
		}
	}
	c := call("1")
	if s := c.Hunt(exts(t, `<extension name="x"><condition field="destination_number" expression="1"><action application="set" data="timezone=America/New_York" inline="true"/></condition>
<condition hour="5"/></extension>`)); s[0].Result != Yes {
		t.Errorf("%+v", s)
	}
}

func TestBrokenXML(t *testing.T) {
	e, err := Parse(`<extension name="ok"/><extension name="bad"><condition field="x"></extension>`)
	if err == nil || len(e) != 1 || e[0].Name != "ok" {
		t.Errorf("%v %+v", err, e)
	}
}
