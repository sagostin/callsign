package models

import (
	"strings"
	"testing"

	"gorm.io/gorm"
)

func TestCallerIDShowCode(t *testing.T) {
	db := destinationsDB(t)
	mustCreate(t, db, &Destination{TenantID: 1, DestinationNumber: "+15125550142", Enabled: true})
	mustCreate(t, db, &Destination{TenantID: 2, DestinationNumber: "+15125550199", Enabled: true})
	gone := Destination{TenantID: 1, DestinationNumber: "+15125550143", Enabled: true}
	mustCreate(t, db, &gone)
	db.Session(&gorm.Session{}).Delete(&gone)

	for show, ok := range map[string]bool{"+15125550142": true, "+15125550199": false, "+15125550143": false, "+15125550100": false} {
		fc := &FeatureCode{Code: "*41", CodeRegex: `^\*41(\d+)$`, Name: "Sales", Function: FnCallerIDShow, Params: FeatureParams{"show": show}}
		if err := fc.Validate(); err != nil {
			t.Fatal(show, err)
		}
		if got := CheckFeatureCodeOwned(db, 1, fc); (got == "") != ok {
			t.Errorf("%s: %q", show, got)
		}
		if fc.Action != FCActionCallerIDShow || fc.Params["number"] != "from_digits" {
			t.Errorf("not filled in: %+v", fc)
		}
	}
	fn, _ := LookupFeatureFunction(FnCallerIDShow)
	for _, p := range []FeatureParams{
		{}, {"show": "${system x}"}, {"show": "+15125550142", "show_name": "${system x}"},
		{"show": "+15125550142", "show_name": strings.Repeat("x", 41)},
	} {
		if _, err := fn.NormalizeParams(p); err == nil {
			t.Errorf("accepted %v", p)
		}
	}
	if p, err := fn.NormalizeParams(FeatureParams{"show": "+15125550142", "show_name": "Sales & Service"}); err != nil || p["show_name"] == "" {
		t.Error(p, err)
	}
}
