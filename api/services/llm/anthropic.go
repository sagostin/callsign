package llm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/anthropics/anthropic-sdk-go"
	"github.com/anthropics/anthropic-sdk-go/option"
)

// ---- Anthropic: the Messages API, through the official Go SDK ----
//
// Structured output (output_config.format) asks for the schema; adaptive
// thinking at low effort keeps a summary quick; the server-side refusal
// fallback lets the provider answer with another model when the asked one
// declines. A refusal or a schema the model couldn't meet is a failed
// attempt, never a half-filled answer.

type anthropicClient struct {
	config
	client anthropic.Client
}

func newAnthropic(c config) *anthropicClient {
	// The profile's own address and key only: never credentials from the
	// server's environment or profile files.
	opts := []option.RequestOption{
		option.WithoutEnvironmentDefaults(),
		option.WithBaseURL(c.base),
		option.WithHTTPClient(c.client),
		option.WithMaxRetries(2),
	}
	if c.key != "" {
		opts = append(opts, option.WithAPIKey(c.key))
	}
	return &anthropicClient{config: c, client: anthropic.NewClient(opts...)}
}

func (a *anthropicClient) Complete(ctx context.Context, r Request) (*Result, error) {
	schema, err := json.Marshal(r.Schema)
	if err != nil {
		return nil, err
	}
	params := anthropic.BetaMessageNewParams{
		Model:     anthropic.Model(a.model),
		MaxTokens: int64(maxTokens(r)),
		Messages:  []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(r.Prompt))},
		Thinking:  anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{}},
		OutputConfig: anthropic.BetaOutputConfigParam{
			Effort: anthropic.BetaOutputConfigEffortLow,
			Format: anthropic.BetaJSONOutputFormatParam{Schema: json.RawMessage(schema)},
		},
		Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
		Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
	}
	if r.System != "" {
		params.System = []anthropic.BetaTextBlockParam{{Text: r.System}}
	}
	msg, err := a.client.Beta.Messages.New(ctx, params)
	if err != nil {
		return nil, a.apiError(err)
	}
	switch msg.StopReason {
	case anthropic.BetaStopReasonRefusal:
		return nil, ErrRefused
	case anthropic.BetaStopReasonMaxTokens:
		return nil, ErrTruncated
	case "schema_enforcement_failed":
		return nil, ErrNotJSON
	}
	var text strings.Builder
	for _, b := range msg.Content {
		if b.Type == "text" {
			text.WriteString(b.Text)
		}
	}
	js, err := checkObject(text.String())
	if err != nil {
		return nil, err
	}
	model := string(msg.Model)
	return &Result{JSON: js, Model: model, InputTokens: int(msg.Usage.InputTokens), OutputTokens: int(msg.Usage.OutputTokens),
		FellBack: model != "" && model != a.model}, nil
}

// apiError turns the SDK's errors into this package's.
func (a *anthropicClient) apiError(err error) error {
	var ae *anthropic.Error
	if errors.As(err, &ae) {
		return &Error{Status: ae.StatusCode, Msg: errorMessage([]byte(ae.RawJSON()), fmt.Sprintf("HTTP %d", ae.StatusCode))}
	}
	if errors.Is(err, context.DeadlineExceeded) || strings.Contains(err.Error(), "Client.Timeout") {
		return &Error{Msg: fmt.Sprintf("the provider didn't answer within %d seconds", int(a.timeout.Seconds()))}
	}
	return &Error{Msg: "couldn't reach the provider: " + err.Error()}
}
