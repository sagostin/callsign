package llm

// The Test button's request: a short two-speaker call and a small summary
// shape, so a profile can be tried before summaries are set up.

// SampleTranscript is a made-up call, as the transcription step writes it.
const SampleTranscript = `Sam Lee: Hi, this is Sam from Northwind. I'm calling about invoice forty-two. We were charged twice for March.
Dana: Sorry about that, Sam. I can see two payments on the account. I'll refund the second one today.
Sam Lee: Thanks. Can you email me when it's done?
Dana: Yes, I'll send a confirmation to the address on file by end of day.`

// SampleSystem is the Test's instruction.
const SampleSystem = "You summarize phone calls for a business's staff. Be brief and factual; don't invent details that weren't said."

// SamplePrompt is the Test's request.
const SamplePrompt = "Summarize this call.\n\nTranscript:\n" + SampleTranscript

// SampleSchema is the Test's answer shape.
var SampleSchema = map[string]interface{}{
	"type": "object",
	"properties": map[string]interface{}{
		"summary":      map[string]interface{}{"type": "string", "description": "Two sentences at most"},
		"action_items": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}},
		"sentiment":    map[string]interface{}{"type": "string", "enum": []string{"positive", "neutral", "negative"}},
	},
	"required":             []string{"summary", "action_items", "sentiment"},
	"additionalProperties": false,
}

// SampleRequest is the whole Test request.
func SampleRequest() Request {
	return Request{System: SampleSystem, Prompt: SamplePrompt, SchemaName: "call_summary", Schema: SampleSchema, MaxTokens: 1024}
}
