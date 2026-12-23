package llm

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"callsign/models"
)

func anthropicServer(t *testing.T, reply func() (int, string)) (*httptest.Server, *map[string]interface{}, *http.Header) {
	t.Helper()
	var body map[string]interface{}
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path %s", r.URL.Path)
		}
		hdr = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		body = nil
		json.Unmarshal(raw, &body)
		st, out := reply()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(st)
		w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	return srv, &body, &hdr
}

func message(model, stop, text string) string {
	b, _ := json.Marshal(map[string]interface{}{
		"id": "msg_1", "type": "message", "role": "assistant", "model": model, "stop_reason": stop,
		"content": []interface{}{
			map[string]interface{}{"type": "thinking", "thinking": "", "signature": "s"},
			map[string]interface{}{"type": "text", "text": text},
		},
		"usage": map[string]int{"input_tokens": 210, "output_tokens": 55},
	})
	return string(b)
}

const goodAnswer = `{"summary":"Sam was charged twice; Dana will refund today.","action_items":["Refund"],"sentiment":"neutral"}`

func TestAnthropic(t *testing.T) {
	model := "claude-opus-5-6"
	srv, body, hdr := anthropicServer(t, func() (int, string) { return 200, message(model, "end_turn", goodAnswer) })
	p := &models.LLMProfile{Format: models.LLMFormatAnthropic, BaseURL: srv.URL, Model: "claude-opus-5-6", APIKeyEncrypted: models.SealSecret("ak-1")}
	c, err := New(p)
	if err != nil {
		t.Fatal(err)
	}
	res, err := c.Complete(context.Background(), SampleRequest())
	if err != nil {
		t.Fatal(err)
	}
	var ans map[string]interface{}
	json.Unmarshal(res.JSON, &ans)
	if ans["sentiment"] != "neutral" || res.InputTokens != 210 || res.OutputTokens != 55 || res.Model != "claude-opus-5-6" || res.FellBack {
		t.Fatalf("result %+v", res)
	}
	b := *body
	if hdr.Get("X-Api-Key") != "ak-1" || !strings.Contains(hdr.Get("Anthropic-Beta"), "server-side-fallback-2026-07-01") {
		t.Errorf("headers %v", *hdr)
	}
	th, _ := b["thinking"].(map[string]interface{})
	oc, _ := b["output_config"].(map[string]interface{})
	f, _ := oc["format"].(map[string]interface{})
	sch, _ := f["schema"].(map[string]interface{})
	if b["model"] != "claude-opus-5-6" || th["type"] != "adaptive" || oc["effort"] != "low" || f["type"] != "json_schema" ||
		sch["additionalProperties"] != false || b["fallbacks"] != "default" || b["max_tokens"] != float64(1024) {
		t.Errorf("body %v", b)
	}
	if _, ok := b["temperature"]; ok {
		t.Error("temperature sent")
	}
	sys, _ := b["system"].([]interface{})
	msgs, _ := b["messages"].([]interface{})
	if len(sys) != 1 || len(msgs) != 1 || !strings.Contains(mustJSON(msgs), "invoice forty-two") {
		t.Errorf("system/messages %v %v", sys, msgs)
	}

	// The provider's fallback model answered.
	model = "claude-opus-4-8"
	res, err = c.Complete(context.Background(), SampleRequest())
	if err != nil || !res.FellBack || res.Model != "claude-opus-4-8" {
		t.Errorf("fallback: %+v %v", res, err)
	}
}

// Credentials in the server's environment are never sent.
func TestAnthropicIgnoresEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "env-key")
	t.Setenv("ANTHROPIC_AUTH_TOKEN", "env-token")
	srv, _, hdr := anthropicServer(t, func() (int, string) { return 200, message("m", "end_turn", goodAnswer) })
	c, _ := New(&models.LLMProfile{Format: models.LLMFormatAnthropic, BaseURL: srv.URL, Model: "m"})
	if _, err := c.Complete(context.Background(), SampleRequest()); err != nil {
		t.Fatal(err)
	}
	if hdr.Get("X-Api-Key") != "" || hdr.Get("Authorization") != "" {
		t.Errorf("environment credentials sent: %v", *hdr)
	}
}

func mustJSON(v interface{}) string { b, _ := json.Marshal(v); return string(b) }

func TestAnthropicFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
		msg    string
	}{
		"refusal":   {200, message("claude-opus-5-6", "refusal", ""), ErrRefused, ""},
		"schema":    {200, message("claude-opus-5-6", "schema_enforcement_failed", `{"summ`), ErrNotJSON, ""},
		"truncated": {200, message("claude-opus-5-6", "max_tokens", `{"summ`), ErrTruncated, ""},
		"not json":  {200, message("claude-opus-5-6", "end_turn", "Here you go"), ErrNotJSON, ""},
		"bad key":   {401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, nil, "invalid x-api-key (HTTP 401)"},
		"bad model": {404, `{"type":"error","error":{"type":"not_found_error","message":"model: claude-nope"}}`, nil, "model: claude-nope (HTTP 404)"},
	} {
		srv, _, _ := anthropicServer(t, func() (int, string) { return tc.status, tc.body })
		c, _ := New(&models.LLMProfile{Format: models.LLMFormatAnthropic, BaseURL: srv.URL, Model: "claude-opus-5-6", APIKeyEncrypted: models.SealSecret("k")})
		_, err := c.Complete(context.Background(), SampleRequest())
		if tc.want != nil && !errors.Is(err, tc.want) {
			t.Errorf("%s: %v", name, err)
		}
		if tc.msg != "" {
			var le *Error
			if !errors.As(err, &le) || le.Error() != tc.msg || !le.Permanent() {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
}
