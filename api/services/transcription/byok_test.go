package transcription

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"callsign/models"
	"callsign/services/llm"
	"callsign/utils/egress"
)

// allowLoopback lets tenant profiles reach the test servers on 127.0.0.1,
// as a system admin's allowed range would.
func allowLoopback(t *testing.T) {
	t.Helper()
	if err := egress.SetAllowedCIDRs([]string{"127.0.0.0/8"}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { egress.SetAllowedCIDRs(nil) })
}

// tenantChat is a tenant's own chat server: it answers with status, and
// counts calls.
func tenantChat(t *testing.T, status int) (*httptest.Server, *atomic.Int32) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		w.WriteHeader(status)
		w.Write([]byte(`{"error":{"message":"invalid api key"}}`))
	}))
	t.Cleanup(srv.Close)
	return srv, &calls
}

func TestBYOKRouting(t *testing.T) {
	f := newFixture(t)
	f.moduleOn(t)
	sys := f.provider()
	newLLMStandIn(t, f, 0)
	one := uint(1)
	own := &models.SpeechProfile{TenantID: &one, Name: "Acme Deepgram", Format: models.SpeechFormatDeepgram, IsDefault: true, Enabled: true}
	f.db.Create(own)
	ownLM := &models.LLMProfile{TenantID: &one, Name: "Acme Claude", Format: models.LLMFormatAnthropic, Model: "claude-opus-5-6", IsDefault: true, Enabled: true}
	f.db.Create(ownLM)
	f.db.Create(&models.Tenant{ID: 2, Name: "U", Domain: "u.test"})

	if p, _ := SpeechProfileFor(f.db, 1); p == nil || p.ID != own.ID {
		t.Errorf("tenant 1 speech: %+v", p)
	}
	if p, _ := LLMProfileFor(f.db, 1); p == nil || p.ID != ownLM.ID {
		t.Errorf("tenant 1 model: %+v", p)
	}
	if p, _ := SpeechProfileFor(f.db, 2); p == nil || p.ID != sys.ID {
		t.Errorf("tenant 2 uses the system's: %+v", p)
	}
	if a := VoicemailAvailability(f.db, 1, 0); a.Provider != "Acme Deepgram" || a.Destination != "api.deepgram.com" {
		t.Errorf("availability: %+v", a)
	}

	// Its own work isn't counted against the plan.
	f.set(t, models.SettingScopeSystem, 0, models.SetTRMinutesPerMonth, 1)
	f.set(t, models.SettingScopeSystem, 0, models.SetSMPerMonth, 1)
	f.db.Create(&models.AIJob{TenantID: 1, Kind: models.AIJobTranscribe, SourceType: "voicemail", SourceID: 99, State: models.AIJobDone, BilledSec: 600})
	f.db.Create(&models.AIJob{TenantID: 1, Kind: models.AIJobSummarize, SourceType: "voicemail", SourceID: 99, State: models.AIJobDone})
	f.db.Create(&models.AIJob{TenantID: 1, Kind: models.AIJobSummarize, SourceType: "voicemail", SourceID: 98, State: models.AIJobDone, BYOK: true})
	if SummariesUsed(f.db, 1, time.Now()) != 1 {
		t.Errorf("summaries used %d", SummariesUsed(f.db, 1, time.Now()))
	}
	m := f.message(t, 120)
	j, err := Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceVoicemail, SourceID: m.ID, Trigger: models.AITriggerOnDemand})
	if err != nil || !j.BYOK || *j.ProfileID != own.ID {
		t.Fatalf("over the plan's minutes on its own provider: %+v %v", j, err)
	}
	f.db.Model(&models.VoicemailMessage{}).Where("id = ?", m.ID).Updates(map[string]interface{}{"transcription_status": "done", "transcription": "Hi"})
	if s, err := EnqueueSummary(f.db, summarizeReq(m.ID, models.AITriggerOnDemand)); err != nil || !s.BYOK {
		t.Fatalf("over the plan's summaries on its own model: %+v %v", s, err)
	}

	// The plan turns its own providers off: the system's take over, and the
	// plan's quota applies again.
	f.set(t, models.SettingScopeSystem, 0, models.SetTRBYOK, false)
	if p, _ := SpeechProfileFor(f.db, 1); p == nil || p.ID != sys.ID {
		t.Errorf("BYOK off: %+v", p)
	}
	m2 := f.message(t, 120)
	if _, err := Enqueue(f.db, Request{TenantID: 1, SourceType: models.AISourceVoicemail, SourceID: m2.ID, Trigger: models.AITriggerOnDemand}); !errors.Is(err, ErrQuota) {
		t.Errorf("BYOK off, over quota: %v", err)
	}
	// A job queued for its own provider moves to the system's when it runs.
	w := NewWorker(f.db, "https://pbx.test")
	if p, err := w.profileFor(j); err != nil || p.ID != sys.ID {
		t.Errorf("queued job after BYOK off: %+v %v", p, err)
	}

	// Calls kept on our servers: its own providers can't take them either.
	f.set(t, models.SettingScopeSystem, 0, models.SetTRBYOK, true)
	f.set(t, models.SettingScopeTenant, 1, models.SetTRThirdParty, false)
	if _, err := LLMProfileFor(f.db, 1); !errors.Is(err, ErrNoOnPremModel) {
		t.Errorf("third party off: %v", err)
	}
}

func TestBYOKFallback(t *testing.T) {
	allowLoopback(t)
	for _, fallback := range []bool{false, true} {
		t.Run(map[bool]string{false: "stays", true: "falls_back"}[fallback], func(t *testing.T) {
			f := newFixture(t)
			f.moduleOn(t)
			f.provider()
			l := newLLMStandIn(t, f, 0)
			srv, calls := tenantChat(t, 401)
			one := uint(1)
			f.db.Create(&models.LLMProfile{TenantID: &one, Name: "Acme model", Format: models.LLMFormatOpenAIChat, BaseURL: srv.URL + "/v1",
				Model: "m", TimeoutSec: 5, IsDefault: true, Enabled: true, FallbackToSystem: fallback})
			w := NewWorker(f.db, "https://pbx.test")
			w.Now = func() time.Time { return time.Now().Add(time.Second) }
			m := f.message(t, 10)
			f.db.Model(&models.VoicemailMessage{}).Where("id = ?", m.ID).Updates(map[string]interface{}{"transcription_status": "done", "transcription": "Hi, it's John."})
			job, err := EnqueueSummary(f.db, summarizeReq(m.ID, models.AITriggerOnDemand))
			if err != nil || !job.BYOK {
				t.Fatalf("enqueue: %+v %v", job, err)
			}
			f.runDue(w)
			f.db.First(job, job.ID)
			if calls.Load() != 1 {
				t.Fatalf("tenant model calls %d", calls.Load())
			}
			if !fallback {
				// A bad key is permanent, and its calls go only where it chose.
				if job.State != models.AIJobFailed || len(l.requests("voicemail_summary")) != 0 {
					t.Errorf("without fallback: %+v", job)
				}
				return
			}
			if job.State != models.AIJobQueued || !job.FellBack || job.BYOK || !strings.Contains(job.Error, "own provider failed") ||
				f.reload(m).SummaryStatus != models.AIJobQueued {
				t.Fatalf("handed over: %+v", job)
			}
			f.runDue(w)
			f.db.First(job, job.ID)
			if job.State != models.AIJobDone || len(l.requests("voicemail_summary")) != 1 {
				t.Fatalf("on the system's: %+v", job)
			}
			if s := models.LatestSummary(f.db, models.AISourceVoicemail, m.ID); s == nil || s.ProfileName != "Local Llama" {
				t.Errorf("stored: %+v", s)
			}
			// It counts against the plan now.
			if SummariesUsed(f.db, 1, time.Now()) != 1 {
				t.Error("the fallback isn't counted")
			}
		})
	}
}

func TestBYOKEgress(t *testing.T) {
	srv, calls := tenantChat(t, 200)
	one := uint(1)
	p := &models.LLMProfile{TenantID: &one, Format: models.LLMFormatOpenAIChat, BaseURL: srv.URL + "/v1", Model: "m", TimeoutSec: 5}
	c, err := llm.New(p)
	if err != nil {
		t.Fatal(err)
	}
	// A tenant's own model can't reach our network.
	if _, err := c.Complete(context.Background(), llm.SampleRequest()); err == nil || !strings.Contains(err.Error(), "not allowed") || calls.Load() != 0 {
		t.Errorf("loopback from a tenant profile: %v (%d calls)", err, calls.Load())
	}
	// The system's can.
	p.TenantID = nil
	c, _ = llm.New(p)
	c.Complete(context.Background(), llm.SampleRequest())
	if calls.Load() != 1 {
		t.Error("system profile blocked")
	}
}

// A provider that only reads aloud never gets audio to transcribe.
func TestVoiceOnlyProviders(t *testing.T) {
	f := newFixture(t)
	f.moduleOn(t)
	sys := f.provider()
	one := uint(1)
	voice := &models.SpeechProfile{TenantID: &one, Name: "Voice", Format: models.SpeechFormatElevenLabs, IsDefault: true, Enabled: true, Speaks: true}
	f.db.Create(voice)
	f.db.Model(voice).Update("transcribes", false)

	if p, _ := SpeechProfileFor(f.db, 1); p == nil || p.ID != sys.ID {
		t.Errorf("speech: %+v", p)
	}
	if v := SpeakingProfiles(f.db, 1); len(v) == 0 || v[0].ID != voice.ID {
		t.Errorf("voices: %+v", v)
	}
	// A job queued before the change moves on too.
	w := &Worker{DB: f.db, Now: time.Now}
	if p, _ := w.profileFor(&models.AIJob{TenantID: 1, ProfileID: &voice.ID}); p == nil || p.ID != sys.ID {
		t.Errorf("queued job: %+v", p)
	}
	f.db.Model(sys).Update("transcribes", false)
	if p, err := SpeechProfileFor(f.db, 1); err == nil {
		t.Errorf("none transcribes: %+v", p)
	}
}
