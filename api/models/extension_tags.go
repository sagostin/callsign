package models

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gorm.io/gorm"
)

// Limits on extension tags.
const (
	MaxExtensionTags = 10
	maxTagLen        = 32
)

var tagRE = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)

// NormalizeTags lowercases, trims, de-duplicates and sorts tags, and checks
// each is a short word (letters, digits, - and _).
func NormalizeTags(in []string) ([]string, error) {
	seen := map[string]bool{}
	out := []string{}
	for _, t := range in {
		t = strings.ToLower(strings.TrimSpace(t))
		t = strings.ReplaceAll(t, " ", "-")
		if t == "" || seen[t] {
			continue
		}
		if len(t) > maxTagLen || !tagRE.MatchString(t) {
			return nil, fmt.Errorf("tag %q: use up to %d letters, digits, - or _", t, maxTagLen)
		}
		seen[t] = true
		out = append(out, t)
	}
	if len(out) > MaxExtensionTags {
		return nil, fmt.Errorf("an extension can have up to %d tags", MaxExtensionTags)
	}
	sort.Strings(out)
	return out, nil
}

// HasAnyTag reports whether the extension carries one of tags.
func (e *Extension) HasAnyTag(tags []string) bool {
	for _, t := range e.Tags {
		if slices.Contains(tags, t) {
			return true
		}
	}
	return false
}

// WhereTag narrows q (on extensions) to those carrying tag. Tags are
// stored as a JSON list, so it matches the quoted word; "_" is escaped,
// as LIKE reads it as a wildcard.
func WhereTag(q *gorm.DB, tag string) *gorm.DB {
	t := strings.ReplaceAll(strings.ToLower(strings.TrimSpace(tag)), "_", `\_`)
	return q.Where(`extensions.tags LIKE ? ESCAPE '\'`, `%"`+t+`"%`)
}
