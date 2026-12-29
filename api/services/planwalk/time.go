package planwalk

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// checkTime compares a condition's time attributes with the call's time, in
// the timezone the channel has.
func (c *Call) checkTime(want map[string]string) Check {
	now := c.At
	if tz := c.Vars["timezone"]; tz != "" {
		loc, err := time.LoadLocation(tz)
		if err != nil {
			return Check{What: "time", Wanted: "the timezone " + tz, Result: Unknown}
		}
		now = now.In(loc)
	}
	names := make([]string, 0, len(want))
	for n := range want {
		names = append(names, n)
	}
	sort.Strings(names)
	ch := Check{What: "time", Value: now.Format("Mon 2006-01-02 15:04 MST"), Result: Yes}
	for _, n := range names {
		ch.Wanted = strings.TrimSpace(ch.Wanted + " " + n + "=" + want[n])
		ok, known := timeMatches(n, want[n], now)
		if !known {
			return Check{What: "time", Value: ch.Value, Wanted: n + "=" + want[n], Result: Unknown}
		}
		if !ok {
			ch.Result = No
		}
	}
	return ch
}

var weekdays = map[string]int{"sun": 1, "mon": 2, "tue": 3, "wed": 4, "thu": 5, "fri": 6, "sat": 7}

func timeMatches(name, want string, now time.Time) (ok, known bool) {
	switch name {
	case "wday":
		return inRanges(want, int(now.Weekday())+1, weekdays)
	case "hour":
		return inRanges(want, now.Hour(), nil)
	case "minute":
		return inRanges(want, now.Minute(), nil)
	case "minute-of-day":
		return inRanges(want, now.Hour()*60+now.Minute()+1, nil)
	case "mday":
		return inRanges(want, now.Day(), nil)
	case "mon":
		return inRanges(want, int(now.Month()), nil)
	case "yday":
		return inRanges(want, now.YearDay(), nil)
	case "year":
		return inRanges(want, now.Year(), nil)
	case "time-of-day":
		return inSpans(want, "-", now.Format("15:04:05"), func(s string) (string, bool) {
			var h, m, sec int
			if n, _ := fmt.Sscanf(s, "%d:%d:%d", &h, &m, &sec); n < 2 {
				return "", false
			}
			return fmt.Sprintf("%02d:%02d:%02d", h, m, sec), true
		})
	case "date-time":
		return inSpans(want, "~", now.Format("2006-01-02 15:04:05"), func(s string) (string, bool) {
			for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04", "2006-01-02"} {
				if t, err := time.Parse(layout, s); err == nil {
					return t.Format("2006-01-02 15:04:05"), true
				}
			}
			return "", false
		})
	}
	return false, false
}

// inRanges is "2-6", "1,7" or "mon-fri".
func inRanges(want string, v int, names map[string]int) (ok, known bool) {
	num := func(s string) (int, bool) {
		s = strings.ToLower(strings.TrimSpace(s))
		if len(s) >= 3 && names[s[:3]] > 0 {
			return names[s[:3]], true
		}
		n, err := strconv.Atoi(s)
		return n, err == nil
	}
	for _, part := range strings.Split(want, ",") {
		from, to, isRange := strings.Cut(part, "-")
		a, okA := num(from)
		b := a
		if isRange {
			var okB bool
			if b, okB = num(to); !okB {
				return false, false
			}
		}
		if !okA || b < a {
			return false, false
		}
		ok = ok || (v >= a && v <= b)
	}
	return ok, true
}

// inSpans is one or more "from<sep>to", both ends included.
func inSpans(want, sep, now string, norm func(string) (string, bool)) (ok, known bool) {
	for _, part := range strings.Split(want, ",") {
		from, to, found := strings.Cut(strings.TrimSpace(part), sep)
		a, okA := norm(strings.TrimSpace(from))
		b, okB := norm(strings.TrimSpace(to))
		if !found || !okA || !okB || b < a {
			return false, false
		}
		ok = ok || (now >= a && now <= b)
	}
	return ok, true
}
