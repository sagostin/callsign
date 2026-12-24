// Package callrequest places calls on request: POST /v1/calls and the
// portal's click-to-call. It rings the "from" extension and, once it
// answers, sends the call through the tenant's dialplan to "to" (so
// outbound routes and the extension's call permissions apply), or plays
// it a message.
package callrequest

import (
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/esl/route"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Var tells an answered message call which request it is (its UUID).
const Var = "call_request"

// IDVar marks every call placed on request, so its call record can close
// the request.
const IDVar = "callsign_call_id"

// Timeouts, in seconds.
const (
	DefaultTimeout = 30
	MinTimeout     = 5
	MaxTimeout     = 120
	MaxSay         = 500
	// A request still open after this long is not counted against the
	// key's concurrent calls (its call record never came).
	stale = 4 * time.Hour
)

// background runs the ringing call; tests make it wait.
var background = func(f func()) { go f() }

// Dialer places calls; *esl.Manager satisfies it.
type Dialer interface {
	IsConnected() bool
	DialAPI(command string, timeout time.Duration) (string, error)
}

// Endpoint is one end of a call.
type Endpoint struct {
	Type   string `json:"type"` // extension | number
	Target string `json:"target"`
}

// Request is what to place.
type Request struct {
	TenantID     uint
	APIKeyID     uint
	UserID       uint
	Source       string
	From         Endpoint
	To           *Endpoint
	CallerIDName string
	AutoAnswer   bool
	TimeoutS     int
	Play, Say    string
}

// Limits bound who may be called and how many at once; zero
// MaxConcurrent is no limit.
type Limits struct {
	AllowExternal bool
	MaxConcurrent int
	// ExtensionTags: from (and an extension to) must carry one of these
	// (nil: any extension).
	ExtensionTags []string
}

// Error is a request refused, with an HTTP status and a stable code.
type Error struct {
	Status int
	Code   string
	Msg    string
}

func (e *Error) Error() string { return e.Msg }

func refuse(status int, code, format string, a ...interface{}) *Error {
	return &Error{status, code, fmt.Sprintf(format, a...)}
}

var (
	extRe    = regexp.MustCompile(`^[0-9A-Za-z_.-]{1,32}$`)
	numberRe = regexp.MustCompile(`^\+?[0-9*#]{1,32}$`)
)

// cleanName is a caller ID name safe inside an originate string.
func cleanName(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) > 60 {
		return "", false
	}
	for _, r := range s {
		if r < 32 || r == 127 || strings.ContainsRune(`'",{}[]\|^`, r) {
			return "", false
		}
	}
	return s, true
}

// Place checks a request, saves it and dials it. The call rings in the
// background; the request is answered or failed when the "from" phone
// answers or doesn't, and ended when its call record arrives.
func Place(db *gorm.DB, d Dialer, r Request, lim Limits) (*models.CallRequest, error) {
	if r.From.Type != "" && r.From.Type != "extension" {
		return nil, refuse(http.StatusBadRequest, "invalid_from", "from must be one of the tenant's extensions")
	}
	if !extRe.MatchString(r.From.Target) {
		return nil, refuse(http.StatusBadRequest, "invalid_from", "from needs an extension")
	}
	var from models.Extension
	if db.Where("tenant_id = ? AND extension = ?", r.TenantID, r.From.Target).First(&from).Error != nil {
		return nil, refuse(http.StatusNotFound, "not_found", "No such extension: %s", r.From.Target)
	}
	if lim.ExtensionTags != nil && !from.HasAnyTag(lim.ExtensionTags) {
		return nil, refuse(http.StatusForbidden, "out_of_scope", "This key may not ring extension %s", from.Extension)
	}
	if !from.Enabled {
		return nil, refuse(http.StatusConflict, "extension_disabled", "Extension %s is turned off", from.Extension)
	}
	name, ok := cleanName(r.CallerIDName)
	if !ok {
		return nil, refuse(http.StatusBadRequest, "invalid_caller_id", "caller_id.name is up to 60 characters, without quotes, commas or brackets")
	}
	if r.TimeoutS == 0 {
		r.TimeoutS = DefaultTimeout
	}
	if r.TimeoutS < MinTimeout || r.TimeoutS > MaxTimeout {
		return nil, refuse(http.StatusBadRequest, "invalid_timeout", "timeout_s must be %d to %d", MinTimeout, MaxTimeout)
	}
	cr := models.CallRequest{TenantID: r.TenantID, APIKeyID: r.APIKeyID, UserID: r.UserID, Source: r.Source,
		FromExtension: from.Extension, CallerIDName: name, AutoAnswer: r.AutoAnswer, TimeoutS: r.TimeoutS,
		Status: models.CallReqRinging}
	switch {
	case r.To != nil:
		if r.Play != "" || r.Say != "" {
			return nil, refuse(http.StatusBadRequest, "invalid_on_answer", "on_answer is for calls without a to")
		}
		switch r.To.Type {
		case "extension":
			var to models.Extension
			if !extRe.MatchString(r.To.Target) || db.Where("tenant_id = ? AND extension = ?", r.TenantID, r.To.Target).First(&to).Error != nil {
				return nil, refuse(http.StatusNotFound, "not_found", "No such extension: %s", r.To.Target)
			}
			if lim.ExtensionTags != nil && !to.HasAnyTag(lim.ExtensionTags) {
				return nil, refuse(http.StatusForbidden, "out_of_scope", "This key may not call extension %s", to.Extension)
			}
		case "number":
			if !numberRe.MatchString(r.To.Target) {
				return nil, refuse(http.StatusBadRequest, "invalid_to", "to.target must be digits, optionally starting with +")
			}
			if !lim.AllowExternal {
				return nil, refuse(http.StatusForbidden, "out_of_scope", "This key may only call the tenant's extensions")
			}
		default:
			return nil, refuse(http.StatusBadRequest, "invalid_to", "to.type must be extension or number")
		}
		cr.ToType, cr.ToTarget = r.To.Type, r.To.Target
	case r.Play != "":
		if r.Say != "" {
			return nil, refuse(http.StatusBadRequest, "invalid_on_answer", "on_answer takes play or say, not both")
		}
		if err := models.ValidateIVRAudio(db, r.TenantID, r.Play); err != nil {
			return nil, refuse(http.StatusBadRequest, "invalid_on_answer", "on_answer.play: %s", err.Error())
		}
		cr.Play = r.Play
	case strings.TrimSpace(r.Say) != "":
		if len(r.Say) > MaxSay {
			return nil, refuse(http.StatusBadRequest, "invalid_on_answer", "on_answer.say is up to %d characters", MaxSay)
		}
		cr.Say = strings.TrimSpace(r.Say)
	default:
		return nil, refuse(http.StatusBadRequest, "invalid_to", "Give a to, or an on_answer message to play")
	}
	if lim.MaxConcurrent > 0 && r.APIKeyID != 0 {
		var open int64
		db.Model(&models.CallRequest{}).Where("api_key_id = ? AND status IN ? AND created_at > ?", r.APIKeyID,
			[]string{models.CallReqRinging, models.CallReqAnswered}, time.Now().Add(-stale)).Count(&open)
		if int(open) >= lim.MaxConcurrent {
			return nil, refuse(http.StatusTooManyRequests, "too_many_calls", "This key already has %d calls under way", open)
		}
	}
	if d == nil || !d.IsConnected() {
		return nil, refuse(http.StatusServiceUnavailable, "switch_unavailable", "The phone system isn't connected")
	}
	var tenant models.Tenant
	if db.Select("id", "domain").First(&tenant, r.TenantID).Error != nil {
		return nil, refuse(http.StatusNotFound, "not_found", "No such tenant")
	}
	if err := db.Create(&cr).Error; err != nil {
		return nil, refuse(http.StatusInternalServerError, "internal", "Couldn't save the call")
	}
	cmd := Command(&cr, &from, tenant.Domain)
	background(func() { dial(db, d, cr, cmd) })
	return &cr, nil
}

// Command is the originate for a request.
func Command(cr *models.CallRequest, from *models.Extension, domain string) string {
	name := cr.CallerIDName
	if name == "" {
		name = from.EffectiveCallerIDName
	}
	if name == "" {
		name = from.Extension
	}
	name, _ = cleanName(name)
	vars := []string{
		"origination_uuid=" + cr.UUID.String(),
		IDVar + "=" + cr.UUID.String(),
		"domain_name=" + domain,
		fmt.Sprintf("originate_timeout=%d", cr.TimeoutS),
		"ignore_early_media=true",
		"origination_caller_id_name='" + name + "'",
		"origination_caller_id_number=" + from.Extension,
	}
	if cr.AutoAnswer {
		vars = append(vars, "sip_auto_answer=true",
			"sip_h_Call-Info=<sip:"+domain+">;answer-after=0",
			"sip_h_Alert-Info=<http://"+domain+">;info=alert-autoanswer;delay=0")
	}
	dial := "user/" + from.Extension + "@" + domain
	if cr.ToType == "" {
		// A message call: the answered call comes back to the feature code
		// module, which plays it.
		vars = append(vars, route.VarName+"="+route.FeatureCodes, Var+"="+cr.UUID.String())
		return fmt.Sprintf("originate {%s}%s '&socket(%s async full)'", strings.Join(vars, ","), dial, route.Address())
	}
	return fmt.Sprintf("originate {%s}%s %s XML %s", strings.Join(vars, ","), dial, cr.ToTarget, domain)
}

var causeRE = regexp.MustCompile(`^[A-Z][A-Z_]+$`)

func dial(db *gorm.DB, d Dialer, cr models.CallRequest, cmd string) {
	body, err := d.DialAPI(cmd, time.Duration(cr.TimeoutS+15)*time.Second)
	body = strings.TrimSpace(body)
	if err != nil {
		body = "-ERR " + strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(err.Error()), "-ERR"))
	}
	now := time.Now()
	if strings.HasPrefix(body, "+OK") {
		db.Model(&models.CallRequest{}).Where("id = ? AND status = ?", cr.ID, models.CallReqRinging).
			Updates(map[string]interface{}{"status": models.CallReqAnswered, "answered_at": now})
		return
	}
	cause := strings.TrimSpace(strings.TrimPrefix(body, "-ERR"))
	if !causeRE.MatchString(cause) {
		cause = "NETWORK_OUT_OF_ORDER"
		log.WithField("call_id", cr.UUID).WithField("reply", body).Warn("Call request: originate failed")
	}
	db.Model(&models.CallRequest{}).Where("id = ? AND status = ?", cr.ID, models.CallReqRinging).
		Updates(map[string]interface{}{"status": models.CallReqFailed, "cause": cause, "ended_at": now})
}

// Ended closes a request when its first leg's call record arrives. A
// call that was never answered is failed, whichever of the record and the
// originate reply comes first.
func Ended(db *gorm.DB, tenantID uint, callUUID, cause string, billsec int) {
	now := time.Now()
	q := db.Model(&models.CallRequest{}).Where("tenant_id = ? AND uuid = ?", tenantID, callUUID)
	if billsec == 0 {
		q.Where("status = ?", models.CallReqRinging).
			Updates(map[string]interface{}{"status": models.CallReqFailed, "cause": cause, "ended_at": now})
	}
	db.Model(&models.CallRequest{}).Where("tenant_id = ? AND uuid = ? AND status IN ?", tenantID, callUUID,
		[]string{models.CallReqRinging, models.CallReqAnswered}).
		Updates(map[string]interface{}{"status": models.CallReqEnded, "cause": cause, "ended_at": now, "duration_s": billsec})
}
