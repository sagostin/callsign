package featurecodes

import (
	"encoding/json"
	"net/url"
	"strconv"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"

	"callsign/models"
	"callsign/services/events"
	"callsign/services/tts"
)

// Request feature codes (integration.request): tell another system
// something through one of the tenant's connectors, or ask it what to do
// next. INTEGRATIONS_DESIGN.md section 5.

// RequestEventType is the envelope type of a feature code's request.
const RequestEventType = "feature_code.request"

// RequestCaller is who dialled the code. Extension is the one the phone
// signed in as, which can be trusted; CallerID is what the call claimed.
type RequestCaller struct {
	Extension string `json:"extension,omitempty"`
	Name      string `json:"name,omitempty"`
	CallerID  string `json:"caller_id,omitempty"`
}

// RequestData is a request's data.
type RequestData struct {
	RequestKey string            `json:"request_key"`
	Code       string            `json:"code"`
	Dialed     string            `json:"dialed"`
	Captures   map[string]string `json:"captures"`
	Collected  map[string]string `json:"collected"`
	Caller     RequestCaller     `json:"caller"`
	CallID     string            `json:"call_id"`
}

// RequestAnswer is what a receiver can answer in wait mode.
type RequestAnswer struct {
	Action      string `json:"action"` // play | say | transfer | hangup; "" = the code's "worked" prompt
	Prompt      string `json:"prompt,omitempty"`
	Text        string `json:"text,omitempty"`
	Destination struct {
		Type   string `json:"type"`
		Target string `json:"target"`
	} `json:"destination"`
}

// parseAnswer reads a wait-mode answer. A 2xx with an empty body is a
// plain "it worked"; anything that isn't a known action is a failure.
func parseAnswer(body string) (RequestAnswer, bool) {
	var a RequestAnswer
	body = strings.TrimSpace(body)
	if body == "" {
		return a, true
	}
	if json.Unmarshal([]byte(body), &a) != nil {
		return a, false
	}
	switch a.Action {
	case "", "play", "say", "transfer", "hangup":
		return a, true
	}
	return a, false
}

// requestData builds a request from the call.
func requestData(ctx *ExecutionContext, collected map[string]string) RequestData {
	captures := map[string]string{}
	for k, v := range ctx.Captures {
		captures[k] = v
	}
	if collected == nil {
		collected = map[string]string{}
	}
	return RequestData{RequestKey: ctx.Params["request_key"], Code: ctx.FeatureCode.Code, Dialed: ctx.DestNumber,
		Captures: captures, Collected: collected, CallID: ctx.UUID,
		Caller: RequestCaller{Extension: ctx.AuthExt, Name: ctx.CallerName, CallerID: ctx.CallerID}}
}

// say is text in the tenant's voice.
func (ctx *ExecutionContext) say(text string) tts.Prompt {
	var speaker *tts.Service
	if m := ctx.Service.Manager(); m != nil {
		speaker = m.TTS
	}
	return speaker.Say(ctx.TenantID, "", text)
}

// sound is what to play for an audio reference, "" for nothing.
func (ctx *ExecutionContext) sound(ref string) string {
	if m := ctx.Service.Manager(); m != nil {
		return m.Sound(ctx.Conn, ctx.TenantID, ref, func(name string) string {
			switch name {
			case "caller_id", "caller_id_number":
				return ctx.CallerID
			case "caller_name", "caller_id_name":
				return ctx.CallerName
			}
			return ""
		})
	}
	return models.ResolveIVRAudio(ctx.DB, ctx.TenantID, ref)
}

// spokenFile is text as the prompt of read.
func (ctx *ExecutionContext) spokenFile(text string) string { return ctx.say(text).File() }

// finishRequest tells the caller how it went: the code's text, or a tone.
func (ctx *ExecutionContext) finishRequest(ok bool) {
	text, tone := ctx.Params["on_success"], promptConfirm
	if !ok {
		text, tone = ctx.Params["on_failure"], promptError
	}
	if strings.TrimSpace(text) != "" {
		ctx.sayText(text)
		return
	}
	ctx.Conn.Execute("playback", tone, true)
}

func handleIntegrationRequest(ctx *ExecutionContext) {
	logger := log.WithFields(log.Fields{"code": ctx.FeatureCode.Code, "tenant_id": ctx.TenantID, "uuid": ctx.UUID})
	id, _ := strconv.Atoi(ctx.Params["connector"])
	var conn models.Connector
	if ctx.DB.Where("id = ? AND tenant_id = ?", id, ctx.TenantID).First(&conn).Error != nil {
		logger.Warn("Request code: its connector is gone")
		ctx.finishRequest(false)
		return
	}
	fields, _ := models.ParseCollect(ctx.Params["collect"])
	collected := map[string]string{}
	for _, f := range fields {
		timeout := 8000
		if f.Terminator == "" {
			timeout = 5000
		}
		digits := ctx.readDigits(ctx.spokenFile(f.Prompt), f.Min, f.Max, timeout)
		if len(digits) < f.Min {
			if ctx.hungUp() {
				return
			}
			ctx.Conn.Execute("playback", promptInvalid, true)
			return
		}
		collected[f.Name] = digits
	}
	data := requestData(ctx, collected)
	path := substitute(ctx, ctx.Params["path"], url.PathEscape)

	if ctx.Params["mode"] != "wait" {
		if !conn.Enabled {
			logger.Info("Request code: its connector is off; queued for when it's on")
		}
		if _, err := events.Queue(ctx.DB, ctx.TenantID, conn.ID, path, RequestEventType, data); err != nil {
			logger.WithError(err).Warn("Request code: couldn't queue the request")
			ctx.finishRequest(false)
			return
		}
		ctx.finishRequest(true)
		return
	}

	if !conn.Enabled {
		ctx.finishRequest(false)
		return
	}
	ms, _ := strconv.Atoi(ctx.Params["timeout_ms"])
	if ms <= 0 || ms > models.MaxRequestWaitMS {
		ms = 4000
	}
	ctx.Conn.Execute("playback", "tone_stream://%(100,100,440)", false) // the caller hears it's working
	r, eventID := events.Call(ctx.DB, ctx.TenantID, &conn, path, RequestEventType, data, time.Duration(ms)*time.Millisecond)
	logger = logger.WithFields(log.Fields{"event_id": eventID, "http": r.Status, "ms": r.MS})
	if !r.OK() {
		logger.WithField("error", r.Error).Info("Request code: the receiver didn't take it")
		ctx.finishRequest(false)
		return
	}
	a, ok := parseAnswer(r.Response)
	if !ok {
		logger.Info("Request code: the answer isn't one CallSign understands")
		ctx.finishRequest(false)
		return
	}
	switch a.Action {
	case "play":
		f := ctx.sound(a.Prompt)
		if f == "" {
			logger.WithField("prompt", a.Prompt).Info("Request code: the answer's sound isn't one this tenant can play")
			ctx.finishRequest(false)
			return
		}
		ctx.Conn.Execute("playback", f, true)
	case "say":
		text := strings.TrimSpace(a.Text)
		if text == "" || len(text) > 500 {
			ctx.finishRequest(false)
			return
		}
		ctx.sayText(text)
	case "transfer":
		// Only where the tenant itself could send the call.
		act, ok := models.ResolveDestination(ctx.DB, ctx.TenantID, ctx.Domain, a.Destination.Type, a.Destination.Target)
		if !ok {
			logger.WithField("destination", a.Destination).Info("Request code: the answer's destination doesn't exist")
			ctx.finishRequest(false)
			return
		}
		ctx.handedOff = true
		ctx.Conn.HandOff(act.App, act.Data)
	case "hangup":
	default:
		ctx.finishRequest(true)
	}
}
