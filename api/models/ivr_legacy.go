package models

import (
	"fmt"
	"strings"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// One IVR engine: every menu runs as a flow graph in the ESL IVR module.
// Menus saved with the older key list (IVRMenuOption rows) are turned into
// the equivalent graph here: on startup (MigrateIVRMenusToFlows), when the
// API is sent a key list, and as a fallback when a call reaches a menu
// that hasn't been converted yet.

// Node ids of a converted menu.
const (
	ivrConvStart = "start"
	ivrConvMenu  = "menu"
	ivrConvExit  = "exit"
)

// IVRFlowFromOptions builds the flow graph for a menu with a key list:
// Start → Menu (the greetings, limits and keys). Keys that send the call
// somewhere become menu options with that destination; "playback" plays
// its sound and returns to the menu; "repeat" returns to the menu; "exit"
// and "hangup" hang up. Running out of attempts plays the exit sound and
// hangs up. skipped describes keys that couldn't be converted.
func IVRFlowFromOptions(m *IVRMenu) (flow IVRFlowData, skipped []string) {
	start := IVRFlowNode{ID: ivrConvStart, Type: IVRNodeStart, Label: "Start", X: 40, Y: 20, Config: map[string]interface{}{}}
	flow.Nodes = append(flow.Nodes, start)
	connect := func(src, port, dst string) {
		flow.Connections = append(flow.Connections, IVRFlowConnection{
			ID: src + "-" + port, SourceID: src, SourceOutput: port, TargetID: dst,
		})
	}

	timeout := m.Timeout
	if timeout <= 0 {
		timeout = 10
	}
	maxDigits := 1
	var options []map[string]interface{}
	seen := map[string]bool{}
	type extra struct {
		port string
		node IVRFlowNode
	}
	var extras []extra
	for _, o := range m.Options {
		digits := strings.TrimSpace(o.Digits)
		if !o.Enabled {
			continue
		}
		if !ivrDigitsRe.MatchString(digits) {
			skipped = append(skipped, fmt.Sprintf("key %q: keys must be 0-9, * or #", o.Digits))
			continue
		}
		if seen[digits] {
			skipped = append(skipped, fmt.Sprintf("key %s is used twice", digits))
			continue
		}
		opt := map[string]interface{}{"digits": digits, "label": o.Description, "destType": "", "destTarget": ""}
		param := strings.TrimSpace(o.ActionParam)
		switch o.Action {
		case IVRActionPlayback:
			if param == "" {
				skipped = append(skipped, fmt.Sprintf("key %s: no sound to play", digits))
				continue
			}
			extras = append(extras, extra{IVROptionPortPrefix + digits, IVRFlowNode{
				ID: "key_" + digits, Type: IVRNodePlayAudio, Label: "Play sound",
				Config: map[string]interface{}{"audioFile": param, "loop": false},
			}})
		case IVRActionRepeat:
			// A menu can't connect to itself, so the key goes through a step
			// that marks the repeat and comes back.
			extras = append(extras, extra{IVROptionPortPrefix + digits, IVRFlowNode{
				ID: "key_" + digits, Type: IVRNodeSetVariable, Label: "Repeat",
				Config: map[string]interface{}{"name": "ivr_repeat", "value": "1"},
			}})
		case IVRActionHangup, IVRActionExit:
			opt["destType"] = DestHangup
		default:
			t := IVROptionDestType(o.Action)
			if _, ok := LookupDestinationType(t); !ok {
				skipped = append(skipped, fmt.Sprintf("key %s: unknown action %q", digits, o.Action))
				continue
			}
			opt["destType"], opt["destTarget"] = t, param
		}
		seen[digits] = true
		options = append(options, opt)
		if len(digits) > maxDigits {
			maxDigits = len(digits)
		}
	}
	if m.DirectDial && m.DigitLen > maxDigits {
		maxDigits = m.DigitLen
	}
	if maxDigits > 20 {
		maxDigits = 20
	}
	interDigit := m.InterDigitTime
	if interDigit < 500 || interDigit > 10000 {
		interDigit = 2000
	}
	retries, timeouts := m.MaxFailures, m.MaxTimeouts
	if retries < 1 || retries > 10 {
		retries = 3
	}
	if timeouts < 1 || timeouts > 10 {
		timeouts = 3
	}
	if timeout > 60 {
		timeout = 60
	}

	// A menu with no keys and no direct dial just plays its greeting.
	if len(options) == 0 && !m.DirectDial {
		prev := ivrConvStart
		for _, s := range []struct{ id, file string }{{"greeting", m.GreetLong}, {ivrConvExit, m.ExitSound}} {
			if strings.TrimSpace(s.file) == "" {
				continue
			}
			flow.Nodes = append(flow.Nodes, IVRFlowNode{ID: s.id, Type: IVRNodePlayAudio, Label: "Play", X: 40, Y: float64(140 * len(flow.Nodes)),
				Config: map[string]interface{}{"audioFile": s.file, "loop": false}})
			connect(prev, "next", s.id)
			prev = s.id
		}
		return flow, skipped
	}

	opts := make([]interface{}, len(options))
	for i := range options {
		opts[i] = options[i]
	}
	flow.Nodes = append(flow.Nodes, IVRFlowNode{ID: ivrConvMenu, Type: IVRNodeGather, Label: m.Name, X: 40, Y: 140,
		Config: map[string]interface{}{
			"promptType": "audio", "audioFile": m.GreetLong, "retryAudioFile": m.GreetShort,
			"ttsText": "", "ttsVoice": "kal", "options": opts,
			"minDigits": 1, "maxDigits": maxDigits, "timeout": timeout, "interDigitTimeout": interDigit,
			"terminator": "#", "validPattern": "", "maxRetries": retries, "maxTimeouts": timeouts,
			"invalidSound": m.InvalidSound, "timeoutSound": "", "loopPrompt": true, "directDial": m.DirectDial,
		}})
	connect(ivrConvStart, "next", ivrConvMenu)
	for i, e := range extras {
		e.node.X, e.node.Y = 420, float64(140+110*i)
		flow.Nodes = append(flow.Nodes, e.node)
		connect(ivrConvMenu, e.port, e.node.ID)
		connect(e.node.ID, "next", ivrConvMenu)
	}
	if strings.TrimSpace(m.ExitSound) != "" {
		flow.Nodes = append(flow.Nodes, IVRFlowNode{ID: ivrConvExit, Type: IVRNodePlayAudio, Label: "Goodbye", X: 40, Y: 420,
			Config: map[string]interface{}{"audioFile": m.ExitSound, "loop": false}})
		connect(ivrConvMenu, "invalid", ivrConvExit)
		connect(ivrConvMenu, "timeout", ivrConvExit)
	}
	return flow, skipped
}

// NormalizeIVRFlow rewrites retired node types in place: a "database" (REST
// lookup) node becomes the Web Request node it duplicated. Its "empty"
// result follows "success" (a Condition can test the stored response).
// It reports whether anything changed.
func NormalizeIVRFlow(f *IVRFlowData) bool {
	changed := false
	converted := map[string]bool{}
	for i := range f.Nodes {
		n := &f.Nodes[i]
		if n.Type != ivrNodeDatabaseRetired {
			continue
		}
		resultVar := IVRConfigString(n.Config, "resultVar")
		if resultVar == "" {
			resultVar = IVRConfigString(n.Config, "result_variable")
		}
		if resultVar == "" {
			resultVar = "db_result"
		}
		n.Type = IVRNodeWebRequest
		n.Config = map[string]interface{}{
			"method": "GET", "url": IVRConfigString(n.Config, "query"), "headers": "", "body": "",
			"timeout": 5, "responseVar": resultVar, "jsonPath": "", "extractedVar": "",
		}
		converted[n.ID] = true
		changed = true
	}
	if !changed {
		return false
	}
	hasSuccess := map[string]bool{}
	for _, c := range f.Connections {
		if converted[c.SourceID] && c.SourceOutput == "success" {
			hasSuccess[c.SourceID] = true
		}
	}
	conns := f.Connections[:0]
	for _, c := range f.Connections {
		if converted[c.SourceID] && (c.SourceOutput == "empty" || c.SourceOutput == "noresults") {
			if hasSuccess[c.SourceID] {
				continue
			}
			c.SourceOutput = "success"
			hasSuccess[c.SourceID] = true
		}
		conns = append(conns, c)
	}
	f.Connections = conns
	return true
}

// ivrNodeDatabaseRetired is the old REST lookup node type.
const ivrNodeDatabaseRetired = "database"

// EffectiveIVRFlow is the graph a call to the menu runs: its saved flow
// (normalized), or its key list converted.
func EffectiveIVRFlow(m *IVRMenu) IVRFlowData {
	if len(m.FlowData.Nodes) > 0 {
		f := m.FlowData
		f.Nodes = append([]IVRFlowNode(nil), f.Nodes...)
		f.Connections = append([]IVRFlowConnection(nil), f.Connections...)
		NormalizeIVRFlow(&f)
		return f
	}
	f, _ := IVRFlowFromOptions(m)
	return f
}

// PrepareIVRMenuForSave makes a menu from the API a flow: a request with a
// key list and no flow is converted (keys that can't be are an error), the
// flow's retired nodes are rewritten, and the key list is dropped. The
// caller deletes the menu's IVRMenuOption rows after saving.
func PrepareIVRMenuForSave(m *IVRMenu) error {
	if len(m.FlowData.Nodes) == 0 && len(m.Options) > 0 {
		flow, skipped := IVRFlowFromOptions(m)
		if len(skipped) > 0 {
			return fmt.Errorf("IVR option: %s", strings.Join(skipped, "; "))
		}
		m.FlowData = flow
	}
	NormalizeIVRFlow(&m.FlowData)
	m.Options = nil
	return nil
}

// MigrateIVRMenusToFlows converts every stored menu once: key lists become
// flows (the option rows are deleted) and retired nodes are rewritten.
func MigrateIVRMenusToFlows(db *gorm.DB) error {
	return RunOnce(db, "ivr_one_engine_v1", func(tx *gorm.DB) error {
		var menus []IVRMenu
		if err := tx.Preload("Options").Find(&menus).Error; err != nil {
			return err
		}
		for i := range menus {
			m := &menus[i]
			changed := false
			if len(m.FlowData.Nodes) == 0 && len(m.Options) > 0 {
				flow, skipped := IVRFlowFromOptions(m)
				for _, s := range skipped {
					log.WithFields(log.Fields{"ivr_menu": m.ID, "tenant_id": m.TenantID}).Warnf("IVR migration: %s (dropped)", s)
				}
				m.FlowData = flow
				changed = true
			}
			if NormalizeIVRFlow(&m.FlowData) {
				changed = true
			}
			if changed {
				if err := tx.Model(&IVRMenu{}).Where("id = ?", m.ID).Update("flow_data", m.FlowData).Error; err != nil {
					return err
				}
			}
			if len(m.Options) > 0 {
				if err := tx.Where("ivr_menu_id = ?", m.ID).Delete(&IVRMenuOption{}).Error; err != nil {
					return err
				}
			}
		}
		return nil
	})
}
