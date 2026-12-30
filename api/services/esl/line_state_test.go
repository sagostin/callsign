package esl

import (
	"errors"
	"strings"
	"testing"

	"callsign/models"
)

func TestLineState(t *testing.T) {
	const busy = `{"row_count":1,"rows":[{"uuid":"a","name":"sofia/internal/web_1002_x","callstate":"ACTIVE","presence_id":"web_1002_x@a.test"}]}`
	users := func(e *models.Extension) ([]string, error) {
		return []string{e.Extension, "web_" + e.Extension + "_x"}, nil
	}
	for _, c := range []struct {
		channels, registered, ext string
		in, on, ok                bool
	}{
		{`{"row_count":0}`, "1001", "1001", true, false, true},
		{`{"row_count":0}`, "web_1001_x", "1001", true, false, true},
		{busy, "web_1002_x", "1002", true, true, true},
		{busy, "", "1002", true, true, true},
		{busy, "", "1001", false, false, true},
		{"-ERR", "1001", "1001", false, false, false},
	} {
		asked := 0
		state := lineState(func(cmd string) (string, error) {
			if cmd == "show channels as json" {
				asked++
				return c.channels, nil
			}
			if c.registered != "" && strings.Contains(cmd, "/"+c.registered+"@a.test") {
				return "sofia/internal/sip:x@10.0.0.1", nil
			}
			return "error/user_not_registered", nil
		}, "a.test", users)
		in, on, ok := state(&models.Extension{Extension: c.ext})
		if in != c.in || on != c.on || ok != c.ok {
			t.Errorf("%+v: %v %v %v", c, in, on, ok)
		}
		if state(&models.Extension{Extension: c.ext}); c.ok && asked != 1 {
			t.Errorf("asked for the channels %d times", asked)
		}
	}
	down := lineState(func(string) (string, error) { return "", errors.New("down") }, "a.test", users)
	if _, _, ok := down(&models.Extension{Extension: "1001"}); ok {
		t.Error("known with the switch down")
	}
	if (*Manager)(nil).LineState("a.test") != nil {
		t.Error("no manager")
	}
}
