package models

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// PageMemberSpec reads one page group member entry: an extension number
// ("1001") or a range of them ("1000-1099"). Ranges may span at most 1000
// numbers.
func PageMemberSpec(s string) (from, to int, err error) {
	s = strings.TrimSpace(s)
	a, b, isRange := strings.Cut(s, "-")
	from, err = strconv.Atoi(strings.TrimSpace(a))
	if err != nil || from < 0 {
		return 0, 0, fmt.Errorf("%q isn't an extension or a range like 1000-1099", s)
	}
	to = from
	if isRange {
		to, err = strconv.Atoi(strings.TrimSpace(b))
		if err != nil || to < from {
			return 0, 0, fmt.Errorf("%q isn't a range like 1000-1099", s)
		}
		if to-from >= 1000 {
			return 0, 0, fmt.Errorf("range %q is too big (at most 1000 numbers)", s)
		}
	}
	return from, to, nil
}

// PageGroupMembers lists the enabled extensions a page group reaches, in
// order, each once. Entries that match no extension are left out.
func PageGroupMembers(db *gorm.DB, tenantID, groupID uint) []string {
	var dests []PageGroupDestination
	db.Where("page_group_id = ? AND enabled = ?", groupID, true).Find(&dests)
	var exts []string
	db.Model(&Extension{}).Where("tenant_id = ? AND enabled = ?", tenantID, true).Pluck("extension", &exts)
	return pageMatch(dests, exts)
}

func pageMatch(dests []PageGroupDestination, exts []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, d := range dests {
		from, to, err := PageMemberSpec(d.Destination)
		if err != nil {
			continue
		}
		for _, e := range exts {
			n, err := strconv.Atoi(e)
			if err != nil || n < from || n > to || seen[e] {
				continue
			}
			// A single number must match exactly: "150" is not extension 0150.
			if !strings.Contains(d.Destination, "-") && strings.TrimSpace(d.Destination) != e {
				continue
			}
			seen[e] = true
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := strconv.Atoi(out[i])
		b, _ := strconv.Atoi(out[j])
		return a < b
	})
	return out
}
