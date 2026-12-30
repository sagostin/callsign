package models

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"gorm.io/gorm"
)

// SplitGroups reads a comma-separated group list ("sales, support"),
// lower-cased, trimmed and without empties or repeats.
func SplitGroups(s string) []string {
	seen := map[string]bool{}
	var out []string
	for _, g := range strings.Split(s, ",") {
		g = strings.ToLower(strings.TrimSpace(g))
		if g != "" && !seen[g] {
			seen[g] = true
			out = append(out, g)
		}
	}
	return out
}

var groupName = regexp.MustCompile(`^[a-z0-9_-]{1,32}$`)

// NormalizeGroups checks and tidies a group list typed by an admin:
// "Sales,support " becomes "sales, support".
func NormalizeGroups(s string) (string, error) {
	groups := SplitGroups(s)
	for _, g := range groups {
		if !groupName.MatchString(g) {
			return "", fmt.Errorf("group %q: use letters, digits, - and _ (up to 32)", g)
		}
	}
	return strings.Join(groups, ", "), nil
}

// PickupGroupsOf is the groups an extension may pick up calls from: its
// pickup groups, or its own call groups when none are set.
func PickupGroupsOf(e *Extension) []string {
	if g := SplitGroups(e.PickupGroup); len(g) > 0 {
		return g
	}
	return SplitGroups(e.CallGroup)
}

// PickupTargets lists the other enabled extensions of the tenant whose call
// groups include one of the caller's pickup groups: the phones whose ringing
// calls the caller's group-pickup code answers.
func PickupTargets(db *gorm.DB, tenantID uint, callerExt string) []string {
	var caller Extension
	if db.Where("tenant_id = ? AND extension = ?", tenantID, callerExt).First(&caller).Error != nil {
		return nil
	}
	groups := map[string]bool{}
	for _, g := range PickupGroupsOf(WithProfile(db, &caller)) {
		groups[g] = true
	}
	if len(groups) == 0 {
		return nil
	}
	var exts []Extension
	db.Select("extension", "call_group", "profile_id").
		Where("tenant_id = ? AND enabled = ? AND (call_group <> '' OR profile_id IS NOT NULL)", tenantID, true).Find(&exts)
	var profiles []ExtensionProfile
	db.Select("id", "call_group").Where("tenant_id = ? AND call_group <> ''", tenantID).Find(&profiles)
	groupOf := map[uint]string{}
	for _, p := range profiles {
		groupOf[p.ID] = p.CallGroup
	}
	var out []string
	for _, e := range exts {
		if e.Extension == callerExt {
			continue
		}
		in := SplitGroups(e.CallGroup)
		if len(in) == 0 && e.ProfileID != nil {
			in = SplitGroups(groupOf[*e.ProfileID])
		}
		for _, g := range in {
			if groups[g] {
				out = append(out, e.Extension)
				break
			}
		}
	}
	sort.Strings(out)
	return out
}
