package handlers

import (
	"fmt"
	"strings"
	"testing"

	"callsign/models"
)

// The admin Forwarding tab sends these fields; they used to be dropped.
func TestUpdateExtensionForwarding(t *testing.T) {
	db, app := newIVRFixture(t)
	h := &Handler{DB: db}
	app.Put("/extensions/:ext", h.UpdateExtension)
	var ext models.Extension
	db.Where("extension = ?", "1001").First(&ext)
	path := fmt.Sprintf("/extensions/%d", ext.ID)

	st, body := ivrRequest(t, app, "PUT", path, map[string]interface{}{
		"do_not_disturb": true, "forward_all_enabled": true, "forward_all_destination": " 5551234 ",
		"forward_no_answer_enabled": true, "forward_no_answer_destination": "1002",
	})
	if st != 200 {
		t.Fatalf("save: %d %s", st, body)
	}
	db.First(&ext, ext.ID)
	if !ext.DoNotDisturb || !ext.ForwardAllEnabled || ext.ForwardAllDestination != "5551234" ||
		!ext.ForwardNoAnswerEnabled || ext.ForwardNoAnswerDestination != "1002" {
		t.Fatalf("not stored: %+v", ext)
	}

	st, body = ivrRequest(t, app, "PUT", path, map[string]interface{}{"forward_busy_enabled": true})
	if st != 400 || !strings.Contains(body, "no number") {
		t.Fatalf("busy forward without a number: %d %s", st, body)
	}
}
