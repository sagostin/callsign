// Package textdiff computes line diffs for display: hunks with line numbers
// (for unified and side-by-side views) plus a unified diff string.
package textdiff

import (
	"fmt"
	"strings"

	"github.com/pmezard/go-difflib/difflib"
)

// Line is one line of a hunk. Kind is "context", "add" or "del".
// Old / New are 1-based line numbers (0 when the line is absent on that side).
type Line struct {
	Kind string `json:"kind"`
	Old  int    `json:"old,omitempty"`
	New  int    `json:"new,omitempty"`
	Text string `json:"text"`
}

// Hunk is a run of changes with surrounding context.
type Hunk struct {
	OldStart int    `json:"old_start"`
	OldLines int    `json:"old_lines"`
	NewStart int    `json:"new_start"`
	NewLines int    `json:"new_lines"`
	Lines    []Line `json:"lines"`
}

// Result is a computed diff.
type Result struct {
	OldName   string `json:"old_name"`
	NewName   string `json:"new_name"`
	Added     int    `json:"added"`
	Removed   int    `json:"removed"`
	OldTotal  int    `json:"old_total"`
	NewTotal  int    `json:"new_total"`
	Identical bool   `json:"identical"`
	Hunks     []Hunk `json:"hunks"`
	Unified   string `json:"unified"`
}

// SplitLines splits text into lines without their terminators.
func SplitLines(s string) []string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// Diff compares two texts line by line. context is the number of unchanged
// lines kept around each change; a negative value keeps the whole file in a
// single hunk.
func Diff(oldName, old, newName, new string, context int) Result {
	a, b := SplitLines(old), SplitLines(new)
	res := Result{OldName: oldName, NewName: newName, OldTotal: len(a), NewTotal: len(b)}

	m := difflib.NewMatcher(a, b)
	var groups [][]difflib.OpCode
	if context < 0 {
		groups = [][]difflib.OpCode{m.GetOpCodes()}
	} else {
		groups = m.GetGroupedOpCodes(context)
	}

	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		first, last := g[0], g[len(g)-1]
		h := Hunk{
			OldStart: first.I1 + 1, OldLines: last.I2 - first.I1,
			NewStart: first.J1 + 1, NewLines: last.J2 - first.J1,
		}
		for _, op := range g {
			switch op.Tag {
			case 'e':
				for i := op.I1; i < op.I2; i++ {
					h.Lines = append(h.Lines, Line{Kind: "context", Old: i + 1, New: op.J1 + (i - op.I1) + 1, Text: a[i]})
				}
			case 'd', 'r', 'i':
				for i := op.I1; i < op.I2; i++ {
					h.Lines = append(h.Lines, Line{Kind: "del", Old: i + 1, Text: a[i]})
					res.Removed++
				}
				for j := op.J1; j < op.J2; j++ {
					h.Lines = append(h.Lines, Line{Kind: "add", New: j + 1, Text: b[j]})
					res.Added++
				}
			}
		}
		res.Hunks = append(res.Hunks, h)
	}
	res.Identical = res.Added == 0 && res.Removed == 0
	if res.Identical {
		res.Hunks = nil
	}
	res.Unified = unified(res)
	return res
}

func unified(r Result) string {
	if r.Identical {
		return ""
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "--- %s\n+++ %s\n", r.OldName, r.NewName)
	for _, h := range r.Hunks {
		fmt.Fprintf(&sb, "@@ -%s +%s @@\n", rangeStr(h.OldStart, h.OldLines), rangeStr(h.NewStart, h.NewLines))
		for _, l := range h.Lines {
			switch l.Kind {
			case "add":
				sb.WriteString("+")
			case "del":
				sb.WriteString("-")
			default:
				sb.WriteString(" ")
			}
			sb.WriteString(l.Text)
			sb.WriteString("\n")
		}
	}
	return sb.String()
}

func rangeStr(start, n int) string {
	if n == 0 {
		return fmt.Sprintf("%d,0", start-1)
	}
	if n == 1 {
		return fmt.Sprintf("%d", start)
	}
	return fmt.Sprintf("%d,%d", start, n)
}
