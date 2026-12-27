package models

import "testing"

func TestRecordingLimit(t *testing.T) {
	plan := func(gb int) *TenantProfile { return &TenantProfile{RecordingStorage: gb} }
	for _, c := range []struct {
		settings string
		plan     *TenantProfile
		want     int64
	}{
		{"{}", nil, -1},
		{"", plan(10), 10 << 30},
		{"{}", plan(0), -1},
		{"{}", plan(-1), -1},
		{`{"recording_storage_gb":null}`, plan(10), 10 << 30},
		{`{"recording_storage_gb":""}`, plan(10), 10 << 30},
		{`{"recording_storage_gb":2}`, plan(10), 2 << 30},
		{`{"recording_storage_gb":0.5}`, nil, 1 << 29},
		{`{"recording_storage_gb":-1}`, plan(10), -1},
	} {
		if got := recordingLimit(c.settings, c.plan); got != c.want {
			t.Errorf("%s %+v: got %d, want %d", c.settings, c.plan, got, c.want)
		}
	}
	if s := (RecordingStorage{Used: 3 << 29, Limit: 10 << 30}).String(); s != "1.5 GB of 10 GB" {
		t.Error(s)
	}
}
