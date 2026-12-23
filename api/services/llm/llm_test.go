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

func chatServer(t *testing.T, reply func(body map[string]interface{}) (int, string)) (*httptest.Server, *http.Header) {
	t.Helper()
	var hdr http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("path %s", r.URL.Path)
		}
		hdr = r.Header.Clone()
		raw, _ := io.ReadAll(r.Body)
		var body map[string]interface{}
		json.Unmarshal(raw, &body)
		st, out := reply(body)
		w.WriteHeader(st)
		w.Write([]byte(out))
	}))
	t.Cleanup(srv.Close)
	return srv, &hdr
}

func chatReply(content, finish string) string {
	b, _ := json.Marshal(map[string]interface{}{
		"model":   "llama3.1:8b",
		"choices": []interface{}{map[string]interface{}{"finish_reason": finish, "message": map[string]interface{}{"content": content}}},
		"usage":   map[string]int{"prompt_tokens": 120, "completion_tokens": 30},
	})
	return string(b)
}

func TestOpenAIChat(t *testing.T) {
	var sent map[string]interface{}
	srv, hdr := chatServer(t, func(b map[string]interface{}) (int, string) {
		sent = b
		return 200, chatReply("```json\n{\"summary\":\"Refund due.\",\"action_items\":[\"Refund\"],\"sentiment\":\"neutral\"}\n```", "stop")
	})
	p := &models.LLMProfile{Format: models.LLMFormatOpenAIChat, BaseURL: srv.URL + "/v1", Model: "llama3.1:8b", APIKeyEncrypted: models.SealSecret("k1")}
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
	if ans["summary"] != "Refund due." || res.InputTokens != 120 || res.OutputTokens != 30 || res.Model != "llama3.1:8b" {
		t.Fatalf("result %+v %s", res, res.JSON)
	}
	if hdr.Get("Authorization") != "Bearer k1" {
		t.Errorf("auth %q", hdr.Get("Authorization"))
	}
	rf, _ := sent["response_format"].(map[string]interface{})
	js, _ := rf["json_schema"].(map[string]interface{})
	if rf["type"] != "json_schema" || js["name"] != "call_summary" || js["strict"] != true || sent["model"] != "llama3.1:8b" {
		t.Errorf("response_format %v", sent["response_format"])
	}
	msgs, _ := sent["messages"].([]interface{})
	if len(msgs) != 2 || !strings.Contains(msgs[0].(map[string]interface{})["content"].(string), "JSON Schema") ||
		!strings.Contains(msgs[1].(map[string]interface{})["content"].(string), "invoice forty-two") {
		t.Errorf("messages %v", msgs)
	}

	// Azure's header.
	p.AuthHeader = "api-key"
	c, _ = New(p)
	c.Complete(context.Background(), SampleRequest())
	if hdr.Get("api-key") != "k1" || hdr.Get("Authorization") != "" {
		t.Errorf("azure headers %v", *hdr)
	}
}

func TestOpenAIChatFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		want   error
		msg    string
	}{
		"not json":  {200, chatReply("Sure! The caller wants a refund.", "stop"), ErrNotJSON, ""},
		"truncated": {200, chatReply(`{"summary":"Ref`, "length"), ErrTruncated, ""},
		"filtered":  {200, chatReply("", "content_filter"), ErrRefused, ""},
		"refusal":   {200, `{"choices":[{"finish_reason":"stop","message":{"content":null,"refusal":"I can't help"}}]}`, ErrRefused, ""},
		"array":     {200, chatReply(`["a"]`, "stop"), ErrNotJSON, ""},
		"no model":  {404, `{"error":{"message":"model 'x' not found"}}`, nil, "model 'x' not found (HTTP 404)"},
	} {
		srv, _ := chatServer(t, func(map[string]interface{}) (int, string) { return tc.status, tc.body })
		c, _ := New(&models.LLMProfile{Format: models.LLMFormatOpenAIChat, BaseURL: srv.URL + "/v1", Model: "x"})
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
	if _, err := New(&models.LLMProfile{Format: models.LLMFormatOpenAIChat}); err == nil {
		t.Error("no model accepted")
	}
	if _, err := New(&models.LLMProfile{Format: "gemini", Model: "x"}); err == nil {
		t.Error("unknown format accepted")
	}
}
