package freeswitch

import (
	"strings"
	"testing"

	"callsign/models"

	"github.com/google/uuid"
)

func TestCDRQueueWait(t *testing.T) {
	h := newCDRTestHandler(t)
	if err := h.DB.AutoMigrate(&models.QueueCallback{}); err != nil {
		t.Fatal(err)
	}
	post := func(vars string) models.CallRecord {
		t.Helper()
		id := uuid.NewString()
		body := strings.Replace(sampleCDR, "3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e90", id, -1)
		body = strings.Replace(body, "<variables>", "<variables><cc_queue>Sales%20Main%40acme.example.com</cc_queue>"+strings.ReplaceAll(vars, "UUID", id), 1)
		if code := postCDR(t, h, body, "text/xml"); code != 200 {
			t.Fatalf("status %d", code)
		}
		var r models.CallRecord
		if err := h.DB.Where("uuid = ?", id).First(&r).Error; err != nil {
			t.Fatal(err)
		}
		return r
	}

	r := post(`<cc_queue_joined_epoch>1766300010</cc_queue_joined_epoch><cc_queue_answered_epoch>1766300033</cc_queue_answered_epoch>`)
	if r.QueueName != "Sales Main@acme.example.com" || r.QueueWaitSec == nil || *r.QueueWaitSec != 23 {
		t.Fatalf("answered: %+v", r)
	}
	for name, vars := range map[string]string{
		"gave up":   `<cc_queue_joined_epoch>1766300010</cc_queue_joined_epoch>`,
		"agent leg": ``,
		// Answered in one queue, sent on to a second, and gave up there.
		"second queue": `<cc_queue_joined_epoch>1766300050</cc_queue_joined_epoch><cc_queue_answered_epoch>1766300033</cc_queue_answered_epoch>`,
	} {
		if r := post(vars); r.QueueWaitSec != nil {
			t.Errorf("%s: waited %d", name, *r.QueueWaitSec)
		}
	}

	// Rung ahead of the queue, the agent they last dealt with answered: the
	// queue module knew nothing of it.
	if r := post(`<cc_queue_joined_epoch>1766300000</cc_queue_joined_epoch><callsign_queue_since>1766300000</callsign_queue_since><callsign_last_agent>1001</callsign_last_agent>`); r.QueueWaitSec == nil || *r.QueueWaitSec != 5 {
		t.Errorf("last agent answered: %+v", r.QueueWaitSec)
	}
	// They didn't, and somebody else did: the wait is the whole of it.
	if r := post(`<cc_queue_joined_epoch>1766300010</cc_queue_joined_epoch><cc_queue_answered_epoch>1766300012</cc_queue_answered_epoch><callsign_queue_since>1766300000</callsign_queue_since>`); r.QueueWaitSec == nil || *r.QueueWaitSec != 12 {
		t.Errorf("last agent didn't answer: %+v", r.QueueWaitSec)
	}

	// Someone rung back: out from the tenant's number, no wait, and the
	// record closes the callback if its worker is gone.
	var cb models.QueueCallback
	h.DB.Create(&models.QueueCallback{QueueID: 1, TenantID: 1, CallerNumber: "x", CallbackNumber: "+15125550191", Status: models.CallbackConnected})
	id := uuid.NewString()
	h.DB.Model(&models.QueueCallback{}).Where("1=1").Update("call_uuid", id)
	body := strings.Replace(sampleCDR, "3b1f6a3e-5d0c-4b8e-9d1a-2f2e6c7d8e90", id, -1)
	body = strings.Replace(body, "<variables>", `<variables><cc_queue>Sales%40acme.example.com</cc_queue><queue_callback>%2B15125550191</queue_callback>
		<callsign_call_id>`+id+`</callsign_call_id><origination_caller_id_number>%2B15125550142</origination_caller_id_number>
		<cc_queue_joined_epoch>1766300010</cc_queue_joined_epoch><cc_queue_answered_epoch>1766300012</cc_queue_answered_epoch>`, 1)
	if code := postCDR(t, h, body, "text/xml"); code != 200 {
		t.Fatalf("status %d", code)
	}
	h.DB.First(&cb)
	if r = (models.CallRecord{}); h.DB.Where("uuid = ?", id).First(&r).Error != nil || r.QueueWaitSec != nil || r.CallerIDNumber != "+15125550142" {
		t.Errorf("callback record: %+v", r)
	}
	if cb.Status != models.CallbackCompleted {
		t.Errorf("callback is %s", cb.Status)
	}
}
