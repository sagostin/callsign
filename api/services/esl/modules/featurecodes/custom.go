package featurecodes

import (
	"callsign/models"
	"callsign/utils/egress"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	log "github.com/sirupsen/logrus"
)

// handleGoTo sends the caller to a number in the tenant's own context.
func handleGoTo(ctx *ExecutionContext) {
	dest := ctx.Params["destination"]
	if dest == "" {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	ctx.Conn.Execute("transfer", fmt.Sprintf("%s XML %s", dest, ctx.Domain), true)
}

// substitute fills ${caller_id}, ${domain}, ${code} and captures into a
// template; escape is applied to each value.
func substitute(ctx *ExecutionContext, tmpl string, escape func(string) string) string {
	vars := map[string]string{
		"caller_id":   ctx.CallerID,
		"extension":   ctx.AuthExt, // signed-in extension; "" if none. Unlike caller_id, it can be trusted.
		"caller_name": ctx.CallerName,
		"domain":      ctx.Domain,
		"code":        ctx.FeatureCode.Code,
		"uuid":        ctx.UUID,
		"tenant_id":   fmt.Sprintf("%d", ctx.TenantID),
	}
	for k, v := range ctx.Captures {
		vars[k] = v
	}
	for k, v := range vars {
		tmpl = strings.ReplaceAll(tmpl, "${"+k+"}", escape(v))
	}
	return tmpl
}

// handleWebhook requests the code's URL, then plays a confirmation tone.
func handleWebhook(ctx *ExecutionContext) {
	raw := ctx.Params["url"]
	lower := strings.ToLower(raw)
	if !strings.HasPrefix(lower, "http://") && !strings.HasPrefix(lower, "https://") {
		ctx.Conn.Execute("playback", promptError, true)
		return
	}
	// Values are query-escaped: the caller controls the digits.
	target := substitute(ctx, raw, url.QueryEscape)
	method := ctx.Params["method"]
	if method != "POST" {
		method = "GET"
	}
	req, err := http.NewRequest(method, target, nil)
	if err != nil {
		log.Errorf("Webhook request failed: %v", err)
		ctx.Conn.Execute("playback", promptError, true)
		return
	}
	// Tenant-configured: may not reach private or local addresses.
	resp, err := egress.Do(req, 5*time.Second)
	if err != nil {
		log.Errorf("Webhook call failed: %v", err)
		ctx.Conn.Execute("playback", promptError, true)
		return
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		ctx.Conn.Execute("playback", promptConfirm, true)
	} else {
		ctx.Conn.Execute("playback", promptError, true)
	}
}

// handleLua executes a Lua script (legacy codes only; not offered in the
// editor).
func handleLua(ctx *ExecutionContext) {
	fc := ctx.FeatureCode
	if fc.LuaScript == "" {
		return
	}
	ctx.Conn.Execute("set", fmt.Sprintf("fc_caller_id=%s", ctx.CallerID), true)
	ctx.Conn.Execute("set", fmt.Sprintf("fc_extension=%s", ctx.AuthExt), true)
	ctx.Conn.Execute("set", fmt.Sprintf("fc_domain=%s", ctx.Domain), true)
	ctx.Conn.Execute("set", fmt.Sprintf("fc_code=%s", fc.Code), true)
	for k, v := range ctx.Captures {
		ctx.Conn.Execute("set", fmt.Sprintf("fc_capture_%s=%s", k, v), true)
	}
	ctx.Conn.Execute("lua", fc.LuaScript, true)
}

// digitsOnly keeps a substituted value from adding words to a command:
// captures and caller IDs are digits (and *, #, +).
func digitsOnly(v string) string {
	return strings.Map(func(r rune) rune {
		if (r >= '0' && r <= '9') || r == '*' || r == '#' || r == '+' || r == '.' || r == '-' ||
			(r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') {
			return r
		}
		return -1
	}, v)
}

// handleCustom runs the code's applications. Each one is checked against
// the tenant dialplan allowlist again here, after substitution, so a row
// changed in the database can't run anything a tenant couldn't save.
func handleCustom(ctx *ExecutionContext) {
	for _, cmd := range models.ParseCustomCommands(ctx.Params["commands"]) {
		data := substitute(ctx, cmd.Data, digitsOnly)
		if models.CustomDialplanValidator == nil {
			log.Error("Custom feature code: no dialplan validator registered")
			return
		}
		if err := models.CustomDialplanValidator(cmd.App, data, ctx.Domain); err != nil {
			log.WithError(err).Warnf("Custom feature code %s: refused", ctx.FeatureCode.Code)
			ctx.Conn.Execute("playback", promptError, true)
			return
		}
		ctx.Conn.Execute(cmd.App, data, true)
	}
}
