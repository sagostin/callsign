package planwalk

import (
	"regexp"
	"strings"
)

// Go's regexp has no lookaheads. The generated dialplan has them in one
// form, at the start of the value: ^(?!no).+$ and ^(?:a|(?!b)c|(?=b)d).
// lookahead reads that form, and returns nil for any other.
func lookahead(expr string) func(string) bool {
	var any []func(string) bool
	for _, alt := range alternatives(expr) {
		rest, anchored := strings.CutPrefix(alt, "^")
		if !anchored {
			return nil
		}
		if f := fromStart(rest); f != nil {
			any = append(any, f)
			continue
		}
		return nil
	}
	return oneOf(any)
}

func oneOf(any []func(string) bool) func(string) bool {
	return func(s string) bool {
		for _, f := range any {
			if f(s) {
				return true
			}
		}
		return false
	}
}

// fromStart matches expr at the start of a value.
func fromStart(expr string) func(string) bool {
	if inner, rest, ok := group(expr, "(?:"); ok && rest == "" {
		var any []func(string) bool
		for _, alt := range alternatives(inner) {
			f := fromStart(alt)
			if f == nil {
				return nil
			}
			any = append(any, f)
		}
		return oneOf(any)
	}
	for _, open := range []string{"(?!", "(?="} {
		if inner, rest, ok := group(expr, open); ok {
			ahead, then := fromStart("(?:"+inner+")"), fromStart(rest)
			if ahead == nil || then == nil {
				return nil
			}
			want := open == "(?="
			return func(s string) bool { return ahead(s) == want && then(s) }
		}
	}
	re, err := regexp.Compile("^(?:" + expr + ")")
	if err != nil {
		return nil
	}
	return re.MatchString
}

// group splits "(?:inner)rest".
func group(expr, open string) (inner, rest string, ok bool) {
	if !strings.HasPrefix(expr, open) {
		return "", "", false
	}
	end := -1
	scan(expr, func(i, depth int, c byte) bool {
		if c == ')' && depth == 0 {
			end = i
			return false
		}
		return true
	})
	if end < 0 {
		return "", "", false
	}
	return expr[len(open):end], expr[end+1:], true
}

// alternatives splits at each | outside any group.
func alternatives(expr string) []string {
	var out []string
	from := 0
	scan(expr, func(i, depth int, c byte) bool {
		if c == '|' && depth == 0 {
			out = append(out, expr[from:i])
			from = i + 1
		}
		return true
	})
	return append(out, expr[from:])
}

// scan visits the characters that aren't escaped or in a [class], with how
// many groups each is inside.
func scan(expr string, visit func(i, depth int, c byte) bool) {
	depth, class := 0, false
	for i := 0; i < len(expr); i++ {
		c := expr[i]
		switch {
		case c == '\\':
			i++
			continue
		case class:
			class = c != ']'
			continue
		case c == '[':
			class = true
			if strings.HasPrefix(expr[i+1:], "^]") {
				i += 2
			} else if strings.HasPrefix(expr[i+1:], "]") {
				i++
			}
			continue
		case c == ')':
			depth--
		}
		if !visit(i, depth, c) {
			return
		}
		if c == '(' {
			depth++
		}
	}
}
