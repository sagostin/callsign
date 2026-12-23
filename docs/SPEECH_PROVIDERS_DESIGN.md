# Speech providers: transcription (STT) at system and tenant level — 2026-12-21

**Status:** step 1 of section 9 is built (T1, 2026-12-23, notes there); the rest is design.
**Related:** `docs/INTEGRATIONS_DESIGN.md` (events, connectors, encrypted secrets), `docs/FEATURE_PARITY_PLAN.md` (modules 2.1, settings inheritance 2.2).

## 0. Summary

- A **speech provider profile** is a set of credentials plus an API format (OpenAI, Deepgram or ElevenLabs). A system admin can create one for the whole system; a tenant can create its own (bring your own key, BYOK).
- By default every tenant uses the **system default** profile, which can be a self-hosted transcription server. In Tenant Settings → Transcription, a tenant admin picks: *System default*, a system profile shared with them, or one of their own profiles. A pick can be made per use (voicemail, call recordings).
- Transcription is a **module** (`transcription`). It only does something for audio that already exists:
  - **Voicemail** transcription needs the voicemail module. Voicemail keeps its own audio, so it doesn't need call recording.
  - **Call recording** transcription needs the recording module, plus a call that was actually recorded.
  - **Live (streaming) transcription** needs neither, because it reads the call's audio while the call is up. It's a later phase (section 7).
- All transcription runs as background jobs. The results feed voicemail-to-email, the portal, `voicemail.transcribed` / `recording.transcribed` webhook events, and later AI summaries.
- TTS should move to the same profile model, so a tenant's ElevenLabs or OpenAI key covers both directions (section 8).

## 1. What exists today

| Piece | Where | State |
|---|---|---|
| `Transcription`, `TranscriptionSegment` tables | `models/recording.go:75`, migrated (`models/provisioning.go:173`) | Never written. |
| `TranscriptionProvider` enum (whisper, openai, google_stt, aws_transcribe, azure_speech, deepgram) | `models/recording.go:21` | Not used by any code. |
| `CallRecording.TranscriptionStatus` | `models/recording.go` | Defaults to `pending` and never changes, so the UI shows every recording as "pending" for ever. |
| `GET /recordings/:id/transcription` | `handlers/tenant_handlers.go:895` | Reads the empty table. |
| Voicemail `TranscriptionEmail` flag, `VoicemailMessage.Transcription` | `models/voicemail.go:30, 74` | Flag stored, nothing transcribes. |
| TTS providers | `models/tts.go` (`TTSConfig.APIKey`), `config.ElevenLabsAPIKey/OpenAIAPIKey` from env | System-level keys only, from environment variables, not per tenant. |

So the storage is mostly there. What's missing is provider configuration, resolution, a worker and the consumers.

## 2. Provider profiles

```go
type SpeechProviderProfile struct {
    ID, UUID
    TenantID     *uint          // nil = system profile
    SharedWith   string         // system profiles only: "all" | "plans" | "tenants" | "none"
    SharedIDs    pq.Int64Array  // plan or tenant ids when SharedWith is plans/tenants
    Name         string         // "System Whisper (on-prem)", "Acme Deepgram"
    Capabilities pq.StringArray // ["stt"], ["tts"], ["stt","tts"]

    Format       string         // "openai" | "deepgram" | "elevenlabs"
    BaseURL      string         // https://api.openai.com/v1, https://api.deepgram.com/v1, or a self-hosted URL
    APIKeyEnc    string         // encrypted with services/encryption; never returned by the API
    Model        string         // "whisper-1" / "gpt-4o-transcribe", "nova-3", "scribe_v1"
    Options      datatypes.JSON // format-specific: diarize, smart_format, punctuate, keyterms, …
    DefaultLang  string         // "" = auto-detect
    TimeoutSec   int            // default 120
    MaxFileMB    int            // OpenAI-format servers often cap at 25 MB
    Enabled      bool
    LastTestedAt *time.Time
    LastTestOK   bool
}
```

- **One adapter per format, not per vendor.** Most self-hosted servers copy one of these APIs, so a `BaseURL` override covers them:
  - **OpenAI format:** OpenAI, Azure OpenAI (different auth header), faster-whisper-server / Speaches, LocalAI, Groq, and most "Whisper API" servers.
  - **Deepgram format:** Deepgram cloud and self-hosted Deepgram.
  - **ElevenLabs format:** Scribe.
- A **Test** button sends a short bundled WAV through the profile and shows the text, the timing and any error.
- Egress rules follow `INTEGRATIONS_DESIGN.md` section 3. Self-hosted servers on private addresses are allowed only for system profiles, or for tenants a system admin has allowed.

### 2.1 Adapter interface

```go
type Transcriber interface {
    Transcribe(ctx context.Context, audio AudioInput, opts TranscribeOptions) (*TranscriptResult, error)
}

type AudioInput struct {
    Path        string // local file (voicemail .wav, recording .wav/.mp3)
    ContentType string
    Channels    int    // 2 = stereo recording, caller/callee on separate channels
    DurationSec float64
}

type TranscribeOptions struct {
    Language        string // "" = auto
    Diarize         bool
    ChannelSpeakers []string // ["caller","agent"] when stereo
    Keyterms        []string // tenant vocabulary: product names, staff names
}

type TranscriptResult struct {
    Text       string
    Language   string
    Confidence float64
    Segments   []Segment // start, end, speaker, text, confidence
    BilledSec  float64
    Raw        json.RawMessage // provider response, kept 7 days for debugging
}
```

How each format maps:

| | OpenAI | Deepgram | ElevenLabs |
|---|---|---|---|
| Request | `POST {base}/audio/transcriptions`, multipart `file`, `model`, `language`, `response_format=verbose_json`, `timestamp_granularities[]=segment` | `POST {base}/listen?model=…&smart_format=true&diarize=…&multichannel=…&language=…`, raw audio body | `POST {base}/speech-to-text`, multipart `file`, `model_id`, `diarize`, `language_code` |
| Auth | `Authorization: Bearer` (Azure: `api-key`) | `Authorization: Token` | `xi-api-key` |
| Segments | `segments[]` | `results.channels[].alternatives[].paragraphs` / `utterances` | `words[]` grouped by speaker |
| Stereo | Split channels with ffmpeg, transcribe each, merge by time | Native `multichannel=true` | Split like OpenAI |

Audio prep goes through the ffmpeg path that already exists in `services/messaging/transcode.go`: resample to 16 kHz, split channels when needed, and chunk files over `MaxFileMB` with overlap.

## 3. Choosing a profile (resolution)

Settings, through the inheritance layer (system → plan → tenant → extension):

| Setting | Values | Default |
|---|---|---|
| `transcription.profile.voicemail` | `system_default` \| profile UUID | `system_default` |
| `transcription.profile.recording` | same | `system_default` |
| `transcription.voicemail.enabled` | bool | plan decides |
| `transcription.recording.enabled` | `off` \| `all` \| `selected` (extensions, queues or numbers flagged "transcribe") | `off` |
| `transcription.language` | `auto` \| BCP-47 | `auto` |
| `transcription.keyterms` | list | empty |
| `transcription.allow_byok` | bool (plan) | true |
| `transcription.allow_third_party` | bool (plan/tenant, lockable) | true |

Resolution for one job:

1. Is the `transcription` module on for the tenant, and is this use (voicemail or recording) enabled? If not, no job is created.
2. Take the chosen profile for the use. `system_default` means the system profile marked default.
3. If the chosen profile is a tenant profile and the plan has `allow_byok = false`, fall back to the system default and show a warning in Tenant Settings.
4. If `allow_third_party = false`, only profiles flagged `on_prem` may be used. Data-residency customers set this, and a system admin can lock it.
5. **Fallback chain (optional):** each profile can name a fallback profile, for example tenant BYOK → system default. The job stays with the tenant's own provider unless the tenant has turned fallback on, so their audio doesn't go somewhere they didn't choose.

**Quota:** the plan gets `max_transcription_minutes_month` for system profiles, enforced like the other limits and shown in Usage & Limits. BYOK minutes don't count against it, because the tenant pays the provider directly.

## 4. Jobs

```go
type TranscriptionJob struct {
    ID, TenantID
    SourceType  string // "voicemail" | "recording"
    SourceID    uint
    ProfileID   uint   // the profile resolved when the job was created (kept for audit)
    State       string // queued | running | done | failed | skipped
    Attempts    int
    NextRunAt   time.Time
    Error       string
    BilledSec   float64
}
```

- **Created** when a voicemail is saved (voicemail module) and when a recording is finalised (the CDR path that already fills a recording's duration and size).
- **Worker:** claims rows with `SELECT … FOR UPDATE SKIP LOCKED`, which is safe with several API nodes. Concurrency is capped per profile, with a default of 4 and a setting to change it. Retries back off: 1 min, 5 min, 30 min, then the job fails.
- **Skips** audio shorter than 1 s (a hang-up after the beep) and audio longer than the plan's maximum.
- **Writes** a `Transcription` row with its segments, and sets `CallRecording.TranscriptionStatus` (the default becomes `none` instead of `pending`). For voicemail it fills `VoicemailMessage.Transcription`.
- **Voicemail email timing:** the email waits for the transcript, up to `transcription.voicemail.email_wait_sec` (default 30 s). After that it is sent without one, so a slow provider never holds up a message.
- **Events:** `voicemail.transcribed` and `recording.transcribed`, each with the text, the language and a link to the segments.
- **Re-run:** a portal button and `POST /v1/recordings/{id}/transcribe` let you transcribe again, with an optional different profile, for example to compare providers.

## 5. API and UI

**System admin, Speech Providers page:**
- List, create and test profiles.
- Mark one as the system default.
- Choose sharing (all tenants, some plans, some tenants).
- See usage per profile.

**Plan editor:**
- Transcription module on or off.
- Minutes per month.
- `allow_byok` and `allow_third_party`.

**Tenant Settings → Transcription:**
- Per-use profile pickers. Each shows "System default (Whisper, on-prem)" or the tenant's own profile.
- "Add your own provider" for BYOK: a form with the format, base URL, key, model and a Test button.
- Language and key terms.
- Recording scope: all calls, or only flagged extensions, queues and numbers.

**Extension and queue forms:** a "Transcribe recordings" switch, shown only when recording scope is `selected`.

**Portal:** voicemail and recording players show the transcript, with segments you can click to jump to that point in the audio.

**Public API** (scopes from `INTEGRATIONS_DESIGN.md`):
- `GET /v1/recordings/{id}/transcript` and `GET /v1/voicemail/messages/{id}/transcript`, under `voicemail:read` or the new `recordings:read`.
- `POST …/transcribe`, under `transcripts:write`.

## 6. Privacy and compliance

- **Recording consent:** transcription adds no new consent need for audio that is already recorded. It does send audio to a third party, though, so the tenant transcription page states where audio goes ("Audio is sent to api.deepgram.com").
- **Retention:** transcripts follow the retention of their audio. Deleting a voicemail or a recording deletes its transcript. Provider `Raw` responses are purged after 7 days.
- **Audit log:** creating, changing or deleting a profile, and changing a tenant's profile choice.
- **Secrets:** keys are encrypted at rest, never returned, and can be replaced but not read back.
- **Provider-side retention** belongs in the profile's Options, for example Deepgram `mip_opt_out` or OpenAI zero-retention when the account allows it.

## 7. Later: live transcription

Real-time transcripts for agent assist, live captions in the operator panel, and AI notes need streaming. That means `mod_audio_fork`, or `mod_audio_stream`, forking the call's audio over WebSocket to a CallSign media service that streams to the provider. Deepgram and ElevenLabs have streaming APIs; OpenAI has its realtime API. This needs no recording, but it is a separate module (`live_transcription`) with its own plan limit on concurrent streams, and a FreeSWITCH module to build and package. Design it after batch transcription ships.

## 8. TTS on the same model

`TTSConfig.APIKey` and the env-only `ELEVENLABS_API_KEY` / `OPENAI_API_KEY` should become `SpeechProviderProfile` rows with `tts` in Capabilities. They then get the same system/tenant/BYOK resolution (`tts.profile` setting), and a tenant who brings an ElevenLabs key gets both STT and TTS. The env variables keep working as a seed: on startup, if they are set and no system profile exists, a system profile is created from them.

## 9. Order of work

1. Profiles model, encryption, the three adapters, the Test button, and the System Speech Providers page. Migrate the TTS env keys into profiles (only for storage; the TTS service reads them in step 6).
   > **Built (T1, 2026-12-23):**
   > - **Model:** `models.SpeechProfile`: name, format, base URL (empty = the vendor's), encrypted key (never returned; replace or remove), Azure's `api-key` header for the OpenAI format, model, language (empty = detect), timeout, size limit, default, on/off, and the last test's result. Only system profiles so far (`TenantID` nil); sharing, capabilities, options and fallback come with tenant profiles.
   > - **Adapters** (`services/speech`): OpenAI format (`/audio/transcriptions`, multipart, `verbose_json` with segments), Deepgram (`/listen`, raw audio, `smart_format`, `utterances`, language detection) and ElevenLabs (`/speech-to-text`, words grouped into segments by speaker and sentence). The providers' error bodies become their messages; 4xx other than 408/429 are permanent. A file over the size limit is refused before sending (chunking comes with recordings).
   > - **System API** `/system/speech-profiles` (list with the formats, create, edit, delete, make default, test). The first profile becomes the default; deleting the default passes it to the oldest other. System profiles may use private addresses (self-hosted servers), so they don't go through the egress guard; tenant profiles will.
   > - **Test** sends a bundled 5-second spoken sample (made for this, no licence question) and shows the text heard, the time taken and the language, or the provider's reason.
   > - **Page:** System → Speech Providers.
   > - **Not done:** moving the TTS env keys into profiles (step 6 needs it, nothing reads them yet).
   > - **Tested live** with a stand-in OpenAI-format server: the sample arrived as a 155 KB WAV on `/v1/audio/transcriptions` with `verbose_json` and the text came back with two segments; a wrong key showed "the provider answered 401: Invalid API key" and was kept as the last test result; an address that doesn't answer said "the provider didn't answer within 5 seconds". Not yet tried against a real model.
2. The `transcription` module, its settings, and resolution, with the plan flags and quota.
3. The job table and worker, then **voicemail first**: transcript in the email, in the portal and in the `voicemail.transcribed` event. This one already has a UI flag waiting for it.
4. Call recording transcription: scope setting, stereo split, segments UI. Fix the `pending` default.
5. Tenant BYOK UI and fallback chain.
6. The TTS service reads profiles.
7. AI summaries on transcripts, then live transcription.
