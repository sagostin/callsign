// Package llm calls a language model for structured answers: a summary of
// a call or voicemail as JSON matching a schema. One adapter per API
// format (SPEECH_PROVIDERS_DESIGN.md section 11.1).
package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"callsign/models"
	"callsign/utils/egress"
)

// Request asks for a JSON answer that matches Schema.
type Request struct {
	System string
	Prompt string
	// SchemaName names the answer's shape ("call_summary").
	SchemaName string
	// Schema is a JSON Schema object: every property listed in required,
	// additionalProperties false, so strict structured output accepts it.
	Schema map[string]interface{}
	// MaxTokens caps the answer; 0 is 2048.
	MaxTokens int
}

// Result is the model's answer.
type Result struct {
	// JSON is the answer, checked to be a JSON object.
	JSON         json.RawMessage `json:"json"`
	Model        string          `json:"model"`
	InputTokens  int             `json:"input_tokens"`
	OutputTokens int             `json:"output_tokens"`
	// FellBack is true when the provider answered with a fallback model
	// after the asked one declined.
	FellBack bool `json:"fell_back,omitempty"`
}

// Client is a profile ready to call.
type Client interface {
	Complete(ctx context.Context, r Request) (*Result, error)
}

// Error is a failed call. Status is the HTTP status, when there was one.
type Error struct {
	Status int
	Msg    string
}

func (e *Error) Error() string {
	if e.Status != 0 {
		return fmt.Sprintf("%s (HTTP %d)", e.Msg, e.Status)
	}
	return e.Msg
}

// Permanent reports whether trying again won't help: the request or the
// key is wrong.
func (e *Error) Permanent() bool {
	return e.Status >= 400 && e.Status < 500 && e.Status != 408 && e.Status != 429
}

// Answers that came back but can't be used. Neither is worth retrying as
// it is.
var (
	ErrRefused   = errors.New("the model declined to answer")
	ErrNotJSON   = errors.New("the model's answer isn't the JSON asked for")
	ErrTruncated = errors.New("the answer was cut off at the token limit")
)

// Formats are the API formats, with their default address and a suggested
// model.
var Formats = []struct {
	Key          string `json:"key"`
	Label        string `json:"label"`
	DefaultURL   string `json:"default_url"`
	DefaultModel string `json:"default_model"`
	Covers       string `json:"covers"`
	Note         string `json:"note,omitempty"`
}{
	{models.LLMFormatAnthropic, "Anthropic", "https://api.anthropic.com", "claude-opus-5-6", "Claude models",
		"Claude Opus 5.6 needs 30-day data retention on the provider's side. Under zero data retention, choose claude-opus-5-5."},
	{models.LLMFormatOpenAIChat, "OpenAI-compatible chat", "https://api.openai.com/v1", "",
		"OpenAI, Azure OpenAI, and self-hosted servers (Ollama, vLLM, LM Studio, LocalAI, llama.cpp)", ""},
}

// KnownFormat reports whether f is a format.
func KnownFormat(f string) bool {
	for _, x := range Formats {
		if x.Key == f {
			return true
		}
	}
	return false
}

func defaultURL(format string) string {
	for _, x := range Formats {
		if x.Key == format {
			return x.DefaultURL
		}
	}
	return ""
}

// Host is where a profile sends text ("api.anthropic.com"), for the pages
// that say so.
func Host(p *models.LLMProfile) string {
	base := defaultURL(p.Format)
	if p.BaseURL != "" {
		base = p.BaseURL
	}
	if u, err := url.Parse(base); err == nil && u.Host != "" {
		return u.Hostname()
	}
	return base
}

// httpClient is a profile's HTTP client. A tenant's own model goes
// through the egress guard, so it can't reach the operator's network.
func httpClient(tenantOwned bool, timeout time.Duration) *http.Client {
	if tenantOwned {
		return egress.Client(timeout)
	}
	return &http.Client{Timeout: timeout}
}

// config is a profile ready to call.
type config struct {
	base, key, authHeader, model string
	timeout                      time.Duration
	client                       *http.Client
}

// New makes the client for a profile.
func New(p *models.LLMProfile) (Client, error) {
	base := defaultURL(p.Format)
	if base == "" {
		return nil, fmt.Errorf("unknown format %q", p.Format)
	}
	if p.BaseURL != "" {
		base = p.BaseURL
	}
	if strings.TrimSpace(p.Model) == "" {
		return nil, errors.New("the profile has no model")
	}
	timeout := time.Duration(p.TimeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 120 * time.Second
	}
	c := config{base: strings.TrimRight(base, "/"), key: models.OpenSecret(p.APIKeyEncrypted), authHeader: p.AuthHeader,
		model: p.Model, timeout: timeout, client: httpClient(p.TenantID != nil, timeout)}
	switch p.Format {
	case models.LLMFormatOpenAIChat:
		return &openAIChat{c}, nil
	}
	return newAnthropic(c), nil
}

func maxTokens(r Request) int {
	if r.MaxTokens > 0 {
		return r.MaxTokens
	}
	return 2048
}

// checkObject makes sure an answer is a JSON object, trimming a Markdown
// code fence a model may wrap it in.
func checkObject(s string) (json.RawMessage, error) {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		s = strings.TrimPrefix(s, "```json")
		s = strings.TrimPrefix(s, "```")
		s = strings.TrimSuffix(strings.TrimSpace(s), "```")
		s = strings.TrimSpace(s)
	}
	var obj map[string]interface{}
	if s == "" || json.Unmarshal([]byte(s), &obj) != nil {
		return nil, ErrNotJSON
	}
	return json.RawMessage(s), nil
}

// do sends a request and decodes a 2xx JSON answer into out.
func (c *config) do(req *http.Request, out interface{}) error {
	resp, err := c.client.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			if ue.Timeout() {
				return &Error{Msg: fmt.Sprintf("the provider didn't answer within %d seconds", int(c.timeout.Seconds()))}
			}
			err = ue.Err
		}
		return &Error{Msg: "couldn't reach the provider: " + err.Error()}
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
	if resp.StatusCode/100 != 2 {
		return &Error{Status: resp.StatusCode, Msg: errorMessage(body, resp.Status)}
	}
	if err := json.Unmarshal(body, out); err != nil {
		return &Error{Status: resp.StatusCode, Msg: "the answer isn't the expected JSON"}
	}
	return nil
}

// errorMessage pulls the message out of an error body:
// {"error":{"message"}}, {"error":"..."} or short text.
func errorMessage(body []byte, status string) string {
	var e struct {
		Error json.RawMessage `json:"error"`
		Msg   string          `json:"message"`
	}
	if json.Unmarshal(body, &e) == nil {
		var o struct {
			Message string `json:"message"`
		}
		var s string
		if json.Unmarshal(e.Error, &o) == nil && o.Message != "" {
			return o.Message
		}
		if json.Unmarshal(e.Error, &s) == nil && s != "" {
			return s
		}
		if e.Msg != "" {
			return e.Msg
		}
	}
	if t := strings.TrimSpace(string(body)); t != "" && len(t) < 300 && !strings.HasPrefix(t, "<") {
		return t
	}
	return status
}
