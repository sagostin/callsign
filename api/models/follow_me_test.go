package models

import "testing"

func TestFollowMeClean(t *testing.T) {
	no := false
	list, err := FollowMeTargets{
		{Number: " 1002 "},
		{Number: ""},
		{Number: "+447700900123", Delay: 10, Timeout: 20, Confirm: &no},
		{Number: "1002", Delay: 5},
	}.Clean()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].Number != "1002" || list[0].Timeout != 30 {
		t.Fatalf("unexpected list %+v", list)
	}
	if list[1].Confirms(true) {
		t.Error("confirm turned off should stay off")
	}
	if !(FollowMeTarget{}).Confirms(true) || (FollowMeTarget{}).Confirms(false) {
		t.Error("confirm defaults to on only for outside numbers")
	}

	for _, bad := range []FollowMeTargets{
		{{Number: "abc"}},
		{{Number: "1002", Delay: 400}},
		{{Number: "1002", Timeout: 2}},
	} {
		if _, err := bad.Clean(); err == nil {
			t.Errorf("%+v should be refused", bad)
		}
	}
	var many FollowMeTargets
	for i := 0; i < FollowMeMax+1; i++ {
		many = append(many, FollowMeTarget{Number: string(rune('0'+i%10)) + "00" + string(rune('0'+i/10))})
	}
	if _, err := many.Clean(); err == nil {
		t.Error("more than the maximum should be refused")
	}
}

func TestFollowMeLegacy(t *testing.T) {
	e := Extension{FollowMeDestination: "07700900123"}
	if l := e.FollowMeList(); len(l) != 1 || l[0].Number != "07700900123" || l[0].Timeout != 30 {
		t.Fatalf("legacy number not read: %+v", l)
	}
	e.SetFollowMe(FollowMeTargets{{Number: "1003", Timeout: 30}, {Number: "1004", Timeout: 30}})
	if e.FollowMeDestination != "1003" || len(e.FollowMeList()) != 2 {
		t.Fatalf("set didn't keep columns in step: %+v", e)
	}
	e.SetFollowMe(FollowMeTargets{})
	if e.FollowMeDestination != "" || e.FollowMeList() != nil {
		t.Fatal("clearing should empty both")
	}
}
