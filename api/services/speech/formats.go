package speech

import (
	"bytes"
	"context"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"strings"
)

// multipartAudio builds a multipart body: the file, then fields.
func multipartAudio(a Audio, fields [][2]string) (*bytes.Buffer, string) {
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	h := textproto.MIMEHeader{}
	h.Set("Content-Disposition", fmt.Sprintf(`form-data; name="file"; filename="%s"`, strings.ReplaceAll(a.Name, `"`, "")))
	h.Set("Content-Type", a.ContentType)
	part, _ := w.CreatePart(h)
	part.Write(a.Data)
	for _, f := range fields {
		if f[1] != "" {
			w.WriteField(f[0], f[1])
		}
	}
	w.Close()
	return &buf, w.FormDataContentType()
}

// ---- OpenAI format: POST {base}/audio/transcriptions ----

type openAI struct{ config }

func (o *openAI) Transcribe(ctx context.Context, a Audio) (*Result, error) {
	if err := o.check(a); err != nil {
		return nil, err
	}
	body, ctype := multipartAudio(a, [][2]string{{"model", o.model}, {"language", o.language},
		{"response_format", "verbose_json"}, {"timestamp_granularities[]", "segment"}})
	req, err := http.NewRequestWithContext(ctx, "POST", o.base+"/audio/transcriptions", body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", ctype)
	if o.key != "" {
		if strings.EqualFold(o.authHeader, "api-key") {
			req.Header.Set("api-key", o.key) // Azure OpenAI
		} else {
			req.Header.Set("Authorization", "Bearer "+o.key)
		}
	}
	var out struct {
		Text     string  `json:"text"`
		Language string  `json:"language"`
		Duration float64 `json:"duration"`
		Segments []struct {
			Start float64 `json:"start"`
			End   float64 `json:"end"`
			Text  string  `json:"text"`
		} `json:"segments"`
	}
	if err := o.do(req, &out); err != nil {
		return nil, err
	}
	r := &Result{Text: strings.TrimSpace(out.Text), Language: out.Language, DurationSec: out.Duration}
	for _, s := range out.Segments {
		r.Segments = append(r.Segments, Segment{Start: s.Start, End: s.End, Text: strings.TrimSpace(s.Text)})
	}
	return r, nil
}

// ---- Deepgram format: POST {base}/listen, raw audio ----

type deepgram struct{ config }

func (d *deepgram) Transcribe(ctx context.Context, a Audio) (*Result, error) {
	if err := d.check(a); err != nil {
		return nil, err
	}
	q := url.Values{"model": {d.model}, "smart_format": {"true"}, "punctuate": {"true"}, "utterances": {"true"}}
	if d.language != "" {
		q.Set("language", d.language)
	} else {
		q.Set("detect_language", "true")
	}
	req, err := http.NewRequestWithContext(ctx, "POST", d.base+"/listen?"+q.Encode(), bytes.NewReader(a.Data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", a.ContentType)
	if d.key != "" {
		req.Header.Set("Authorization", "Token "+d.key)
	}
	var out struct {
		Metadata struct {
			Duration float64 `json:"duration"`
		} `json:"metadata"`
		Results struct {
			Channels []struct {
				DetectedLanguage string `json:"detected_language"`
				Alternatives     []struct {
					Transcript string `json:"transcript"`
				} `json:"alternatives"`
			} `json:"channels"`
			Utterances []struct {
				Start      float64 `json:"start"`
				End        float64 `json:"end"`
				Speaker    *int    `json:"speaker"`
				Transcript string  `json:"transcript"`
			} `json:"utterances"`
		} `json:"results"`
	}
	if err := d.do(req, &out); err != nil {
		return nil, err
	}
	r := &Result{DurationSec: out.Metadata.Duration, Language: d.language}
	if ch := out.Results.Channels; len(ch) > 0 {
		if ch[0].DetectedLanguage != "" {
			r.Language = ch[0].DetectedLanguage
		}
		if len(ch[0].Alternatives) > 0 {
			r.Text = strings.TrimSpace(ch[0].Alternatives[0].Transcript)
		}
	}
	for _, u := range out.Results.Utterances {
		s := Segment{Start: u.Start, End: u.End, Text: strings.TrimSpace(u.Transcript)}
		if u.Speaker != nil {
			s.Speaker = fmt.Sprintf("speaker %d", *u.Speaker+1)
		}
		r.Segments = append(r.Segments, s)
	}
	return r, nil
}

// ---- ElevenLabs format: POST {base}/speech-to-text ----

type elevenLabs struct{ config }

func (e *elevenLabs) Transcribe(ctx context.Context, a Audio) (*Result, error) {
	if err := e.check(a); err != nil {
		return nil, err
	}
	body, ctype := multipartAudio(a, [][2]string{{"model_id", e.model}, {"language_code", e.language}, {"diarize", "true"}})
	req, err := http.NewRequestWithContext(ctx, "POST", e.base+"/speech-to-text", body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", ctype)
	if e.key != "" {
		req.Header.Set("xi-api-key", e.key)
	}
	var out struct {
		Text         string `json:"text"`
		LanguageCode string `json:"language_code"`
		Words        []struct {
			Text      string  `json:"text"`
			Start     float64 `json:"start"`
			End       float64 `json:"end"`
			Type      string  `json:"type"` // word, spacing, audio_event
			SpeakerID string  `json:"speaker_id"`
		} `json:"words"`
	}
	if err := e.do(req, &out); err != nil {
		return nil, err
	}
	r := &Result{Text: strings.TrimSpace(out.Text), Language: out.LanguageCode}
	// Words become segments: a new one when the speaker changes or after
	// a sentence ends.
	var cur *Segment
	for _, w := range out.Words {
		if w.Type == "audio_event" {
			continue
		}
		if w.End > r.DurationSec {
			r.DurationSec = w.End
		}
		if w.Type == "spacing" {
			if cur != nil {
				cur.Text += w.Text
			}
			continue
		}
		if cur == nil || cur.Speaker != w.SpeakerID {
			r.Segments = append(r.Segments, Segment{Start: w.Start, Speaker: w.SpeakerID})
			cur = &r.Segments[len(r.Segments)-1]
		}
		cur.Text += w.Text
		cur.End = w.End
		if strings.HasSuffix(w.Text, ".") || strings.HasSuffix(w.Text, "?") || strings.HasSuffix(w.Text, "!") {
			cur = nil
		}
	}
	for i := range r.Segments {
		r.Segments[i].Text = strings.TrimSpace(r.Segments[i].Text)
		r.Segments[i].Speaker = strings.ReplaceAll(r.Segments[i].Speaker, "_", " ")
	}
	return r, nil
}
