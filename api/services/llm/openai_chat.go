package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
)

// ---- OpenAI-compatible chat: POST {base}/chat/completions ----
//
// response_format json_schema asks for the shape. Servers that ignore it
// (some self-hosted ones) still work while the answer parses as JSON;
// the prompt asks for JSON too.

type openAIChat struct{ config }

func (o *openAIChat) Complete(ctx context.Context, r Request) (*Result, error) {
	schema, _ := json.Marshal(r.Schema)
	system := r.System
	if system != "" {
		system += "\n\n"
	}
	system += "Answer with one JSON object that matches this JSON Schema, and nothing else:\n" + string(schema)
	body := map[string]interface{}{
		"model": o.model,
		"messages": []map[string]string{
			{"role": "system", "content": system},
			{"role": "user", "content": r.Prompt},
		},
		"max_tokens": maxTokens(r),
		"response_format": map[string]interface{}{
			"type":        "json_schema",
			"json_schema": map[string]interface{}{"name": r.SchemaName, "schema": r.Schema, "strict": true},
		},
	}
	b, _ := json.Marshal(body)
	req, err := http.NewRequestWithContext(ctx, "POST", o.base+"/chat/completions", bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if o.key != "" {
		if strings.EqualFold(o.authHeader, "api-key") {
			req.Header.Set("api-key", o.key) // Azure OpenAI
		} else {
			req.Header.Set("Authorization", "Bearer "+o.key)
		}
	}
	var out struct {
		Model   string `json:"model"`
		Choices []struct {
			FinishReason string `json:"finish_reason"`
			Message      struct {
				Content *string `json:"content"`
				Refusal *string `json:"refusal"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := o.do(req, &out); err != nil {
		return nil, err
	}
	if len(out.Choices) == 0 {
		return nil, ErrNotJSON
	}
	ch := out.Choices[0]
	switch {
	case ch.Message.Refusal != nil && *ch.Message.Refusal != "":
		return nil, ErrRefused
	case ch.FinishReason == "content_filter":
		return nil, ErrRefused
	case ch.FinishReason == "length":
		return nil, ErrTruncated
	case ch.Message.Content == nil:
		return nil, ErrNotJSON
	}
	js, err := checkObject(*ch.Message.Content)
	if err != nil {
		return nil, err
	}
	model := out.Model
	if model == "" {
		model = o.model
	}
	return &Result{JSON: js, Model: model, InputTokens: out.Usage.PromptTokens, OutputTokens: out.Usage.CompletionTokens}, nil
}
