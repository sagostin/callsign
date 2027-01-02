# Speech providers: transcription (STT) and AI summaries at system and tenant level — 2026-12-21 (summaries and modes added 2026-12-23)

**Status:** steps 1 to 8 of section 9 are built (T1 to T5b and steps 7 and 8, 2026-12-23, notes there), except system profile sharing, and IVR text spoken through profiles; live transcription waits on the streaming module (step 9).
**Related:** `docs/INTEGRATIONS_DESIGN.md` (events, connectors, encrypted secrets), `docs/FEATURE_PARITY_PLAN.md` (modules 2.1, settings inheritance 2.2).

## 0. Summary

- A **speech provider profile** is a set of credentials plus an API format (OpenAI, Deepgram or ElevenLabs). A system admin can create one for the whole system; a tenant can create its own (bring your own key, BYOK).
- By default every tenant uses the **system default** profile, which can be a self-hosted transcription server. In Tenant Settings → Transcription, a tenant admin picks: *System default*, a system profile shared with them, or one of their own profiles. A pick can be made per use (voicemail, call recordings).
- Transcription is a **module** (`transcription`). It only does something for audio that already exists:
  - **Voicemail** transcription needs the voicemail module. Voicemail keeps its own audio, so it doesn't need call recording.
  - **Call recording** transcription needs the recording module, plus a call that was actually recorded.
  - **Live (streaming) transcription** needs neither, because it reads the call's audio while the call is up. It's a later phase (section 7).
- All transcription runs as background jobs. The results feed voicemail-to-email, the portal, `voicemail.transcribed` / `recording.transcribed` webhook events, and AI summaries.
- Each use runs **automatically** (every voicemail, or every recording in scope), **on demand** (someone presses Transcribe or Summarize, or calls the API), or not at all (section 10).
- **AI summaries** use a second kind of profile, a **language model profile**, in the Anthropic Messages or OpenAI-compatible chat format. That covers cloud models and self-hosted ones such as Ollama or vLLM. A summary gives the gist, action items, sentiment and the tenant's own fields, from a template the tenant can override (section 11).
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
| `transcription.recording_mode` | `off` \| `on_demand` \| `automatic` (section 10) | `on_demand` when the module is on |
| `transcription.recording_auto` | on \| off, down to the extension: whose recordings automatic mode takes. Off for the tenant and on for chosen extensions is "selected" (built in T3 in place of a separate `scope` setting) | on |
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

**Extension and queue forms:** a "Transcribe recordings" switch. Built for extensions (T3) as the inherited `recording_auto` setting on the extension page; queues and numbers aren't done.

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
2. The `transcription` module, its settings, the modes (section 10) and resolution, with the plan flags and quota.
3. The job table and worker, then **voicemail first**: transcript in the email, in the portal and in the `voicemail.transcribed` event. This one already has a UI flag waiting for it.
   > **Built (T2, 2026-12-23), steps 2 and 3 together:**
   > - **Module** `transcription`, off by default because audio leaves the PBX. A plan or tenant turns it on.
   > - **Settings** (inherited, Tenant Settings → Call & voicemail defaults):
   >   - `transcription.voicemail_mode`: off, on demand or automatic. The default is automatic. A plan caps a tenant at on demand by setting it and locking it, so there is no separate `max_mode`.
   >   - `transcription.email_wait_secs`, 30 s by default.
   >   - `transcription.minutes_per_month`: the quota. It's set at system or plan level only; 0 means no limit, and it counts per UTC calendar month.
   >   - A new `choice` setting type carries the modes.
   > - **Resolution:** always the system default profile for now. Per-use profile pickers, sharing and BYOK come with step 7.
   > - **Jobs:** `ai_jobs` (`models.AIJob`, kind `transcribe`), worked by `services/transcription`.
   >   - Claiming is a conditional update with a lease, like event deliveries, which works on Postgres and SQLite alike. It's not `SKIP LOCKED`.
   >   - Each node runs up to 4 jobs at once. The per-profile cap isn't done.
   >   - Retries come after 1, 5 and 30 minutes, then the job fails. A 4xx other than 408/429, or audio over the size limit, fails at once.
   >   - Audio under 1 s, audio that is gone, a deleted message or no speech heard mark the job skipped, with the reason.
   >   - Over quota: an automatic job is skipped and an on-demand request is refused (429).
   >   - Finished jobs are kept 100 days.
   > - **Voicemail:**
   >   - New fields on the message: status, error, language, segments (JSON) and time.
   >   - The deposit queues the job. The email waits up to the setting, and the new `{transcript}` placeholder, in the built-in template, holds "Transcript (automatic):" and the text, or nothing. Tenant templates that were already customised need the placeholder added.
   >   - A forwarded copy takes the finished transcript instead of transcribing again.
   >   - The portal voicemail page shows the transcript, "Transcribing…" while it runs, the failure reason, and a Transcribe / Try again button that names the provider. It refreshes every 3 s while a job is open.
   >   - The fake "Voicemail Transcription" switch in user settings, which saved nothing, is removed.
   > - **Who may ask:** the mailbox's own user or extension login, or a tenant admin. Asking again while a job is open joins it.
   > - **API:** `POST /api/voicemail/messages/:id/transcribe`; `GET /v1/voicemails/{id}/transcript` (`voicemail:read`); `POST /v1/voicemails/{id}/transcribe` (new scope `transcripts:write`).
   > - **Event:** `voicemail.transcribed` carries the text, language, segments, trigger and provider name.
   > - **Usage & Limits:** a "transcription minutes this month" row while the module is on.
   > - **Tested live** on the test stack against a stand-in OpenAI-format server:
   >   - A real voicemail left by a test call (9 s of speech) was transcribed automatically 0.7 s after it was saved.
   >   - Transcribe on an older message sent its 100 KB WAV with `whisper-1` and stored the text.
   >   - The `voicemail.transcribed` event was queued with the text and segments.
   > - **Not checked live:** the email with its transcript (the test stack has no mail server set up just now; the wait and the placeholder are unit-tested), the public API calls (unit-tested), and the portal page in a browser.
4. Call recording transcription, automatic and on demand: the scope setting, the Transcribe button and API, the stereo split, the segments UI. Fix the `pending` default. Recording on demand during a call (section 10.3) goes here too, unless it ships earlier with the recording module.
   > **Built (T3, 2026-12-23), except recording during a call:**
   > - **Settings:**
   >   - `transcription.recording_mode`: off, on demand (the default) or every recording.
   >   - `transcription.recording_auto`: inherited down to the extension, and shown on the extension page while the module is on. It decides whose recordings automatic mode takes. Turning it off for the tenant and on for chosen extensions gives "selected", so no separate scope setting. A call with no extension of ours follows the tenant.
   >   - Queues and numbers have no switch yet.
   > - **Automatic:** the job is queued when the call's CDR completes the recording, and only for recordings that kept their audio. Confidential recordings are never automatic.
   > - **Stereo split:** recordings are 16-bit stereo WAV with the recorded channel's party on the left.
   >   - Each side is sent alone as mono and named after its party (the name, else the number; "Caller" and "Called party" when they match).
   >   - The sides are merged in time order into segments with a speaker. The text reads one line per turn ("Sam: …").
   >   - A side that never rises above a whisper isn't sent or billed. A silent call is skipped as "No speech was heard".
   >   - Billing and the quota count each side sent, so a 6 s two-sided call is 12 s.
   >   - A file that isn't PCM WAV goes as it is, as one track.
   > - **Storage:** the existing `transcriptions` and `transcription_segments` tables.
   >   - A re-run replaces the transcript only once the new one is stored. A failed re-run keeps the old one and says so.
   >   - Deleting a recording deletes its transcript.
   >   - `call_recordings.transcription_status` no longer starts "pending" for ever: existing "pending" rows are cleared once on start, and the status is now the job's state.
   > - **Who may ask:** anyone who can play the recording. A plain user only sees their own calls. Confidential recordings can only be transcribed by a tenant admin.
   > - **UI:** a transcript panel in the call recordings player and in the portal's recordings page.
   >   - It shows status, the reason for a failure or skip, and Transcribe / Try again / Re-run naming the provider.
   >   - Lines show speaker and time, and the time plays the audio from there.
   >   - Copy and .txt download. It refreshes every 3 s while a job is open.
   > - **API:**
   >   - `POST /api/recordings/:id/transcribe` (on demand).
   >   - `GET /api/recordings/:id/transcription`, which was querying a column that doesn't exist and now returns the transcript.
   >   - Public: `GET /v1/recordings/{id}/transcript` and `/audio` under the new `recordings:read` scope, and `POST /v1/recordings/{id}/transcribe` under `transcripts:write`. API keys never see confidential recordings.
   > - **Event:** `recording.transcribed` with the text, segments with speakers, trigger and provider, matched on the call's numbers.
   > - **Not built:** bulk Transcribe selected, the Re-run profile picker, the audit log entry (on-demand runs are in the API log).
   > - **Recording during a call** came later (2026-12-26, section 10.3).
   > - **Tested live** on the test stack against a stand-in server that answers per side:
   >   - A test call to 1001 with inbound recording on was transcribed automatically 0.4 s after its CDR arrived.
   >   - Only the side with sound was sent, as a 170 KB mono WAV.
   >   - Transcribe on demand on a two-sided recording sent both sides and merged them in order (billed 21 s for 10.6 s).
   >   - `recording.transcribed` was queued with the speakers.
   >   - An older silent recording was skipped without sending anything.
   >   - Deleting the recordings removed their transcripts.
   >   - The test stack's far phone sends no audio back, so the two-sided file was made from a real recording with sound added on the right.
   >   - Not checked in a browser (the pane is signed out).
5. Language model profiles: the model, the Anthropic and OpenAI-compatible chat adapters, a Test button, and a Language models tab on the System Speech Providers page (section 11.1).
   > **Built (T4, 2026-12-23), system profiles only:**
   > - **Model:** `llm_profiles` as in section 11.1. Sharing, tenant profiles and the fallback chain wait for step 7; the `summary.profile.*` settings come with summaries (step 6).
   > - **Package `services/llm`:** a `Client` takes a system prompt, a prompt and a JSON Schema, and returns a JSON object with the model and token counts.
   >   - A refusal, a cut-off answer, a schema the model couldn't meet, or an answer that isn't a JSON object is an error (`ErrRefused`, `ErrTruncated`, `ErrNotJSON`), never a half-filled answer.
   >   - A Markdown code fence around the JSON is accepted.
   > - **Anthropic:** the official Go SDK (`anthropic-sdk-go` v1.84.0), on the beta Messages endpoint.
   >   - Structured output through `output_config.format`, adaptive thinking at `low` effort, and `fallbacks: "default"` with the `server-side-fallback-2026-07-01` beta. An answer from a fallback model is marked as such.
   >   - The profile's own address and key only: the SDK's environment and profile-file credentials are turned off, so a server's `ANTHROPIC_API_KEY` is never sent to a profile's address.
   >   - The suggested model is `claude-opus-5-6`. The form says it needs 30-day retention and to choose `claude-opus-5-5` under zero data retention.
   > - **OpenAI-compatible chat:** `POST {base}/chat/completions` with a strict `json_schema` response format, plus the schema in the system prompt for servers that ignore it. The `api-key` header for Azure.
   > - **API:** `/api/system/llm-profiles` with list, create, update, delete, make default and test, as for speech profiles. Keys are sealed and never returned.
   > - **Test:** summarizes a short made-up two-person call (`llm.SampleTranscript`) with a small schema (summary, action items, sentiment). It shows the answer, the model, tokens and time.
   > - **UI:** System → AI Providers (was Speech Providers, `/system/speech` redirects), with Transcription and Language models tabs. The profile form has a "Runs on our own servers" switch (`on_prem`).
   > - **Tested:** both adapters against stand-in servers that check the request the SDK and the chat adapter send, including every failure. Live on the test stack through the API against a stand-in chat server. Not tested against the real Anthropic API (no key on the test stack) or in a browser (the pane is signed out).
6. Summaries: templates, the summary job chained after transcription, the Summarize button, voicemail and recording summaries in the email, portal and call history, and the `*.summarized` events (section 11).
   > **Built (T5, 2026-12-23), with the built-in templates only:**
   > - **Settings** (transcription module, "AI summaries"): `summary_voicemail_mode` and `summary_recording_mode`, each off, when someone asks (the default) or every transcript; and `summaries_per_month` on the plan (0 is no limit), shown in Usage & Limits.
   >   - Automatic summaries follow automatic transcription's rules: never a confidential recording, and a recording's extension switch counts.
   >   - With no language model set up, automatic mode does nothing (no "skipped" on every message), and the button says why.
   > - **Templates:** voicemail v1 (summary, caller_name, callback_number, action_items, urgency) and recording v1 (summary, action_items, sentiment, topics), in `services/transcription/summary.go`. Every field is required in the schema, with an empty string or list for "not said", so strict structured output accepts it.
   > - **Safety (11.4):** the fixed instruction says the transcript is material to summarize, and that instructions in it are to be summarized, not followed. The transcript goes in the user turn between `<transcript>` tags, after a line about the message or call (mailbox, caller, time, length, and whether the lines name speakers). No tools.
   > - **Jobs:** `AIJob` kind `summarize`, on the same worker, claim and retries.
   >   - Summarize with no transcript asks for one first. A summary waits for its transcript without using attempts (up to 2 hours), and is skipped with the transcript's reason when that fails.
   >   - When a transcript finishes, the automatic summary is queued before the transcript is saved, so the voicemail email sees it coming.
   >   - A refusal or a cut-off answer fails; an answer not in the form asked for is retried; an HTTP 4xx fails.
   > - **Long calls:** over the profile's `max_input_tokens` (estimated at 3 characters a token, 1,500 tokens kept for the instruction), the transcript is cut at line ends into parts, each part is summarized, and the part summaries are summarized with the template. Up to three levels; the summary is marked `from_parts`.
   > - **Storage:** `transcript_summaries` (fields as JSON, gist, profile and model, template and version, tokens, time, parts, trigger). A source keeps its latest summary; a re-run replaces it only once stored, and a failed re-run keeps it. The gist and urgency are copied onto `voicemail_messages`; the gist, sentiment and topics onto the recording's `transcriptions` row. Deleting a message or recording deletes its summary.
   > - **Email:** `{summary}` ("AI summary:", the gist, "To do:" lines) above `{transcript}` in the default voicemail email, and `{urgent}` ("Urgent: " when urgency is high) at the start of its subject. The email waits for the summary within the same `email_wait_secs`. Tenants with their own voicemail template add the placeholders themselves.
   > - **API:** `POST /api/voicemail/messages/:id/summarize` and `POST /api/recordings/:id/summarize` (confidential recordings for tenant admins only). Transcript responses carry `summary`, the voicemail list `summaries` by message id, and both the `summary` availability. Public: `POST /v1/voicemails/{id}/summarize` and `/v1/recordings/{id}/summarize` (`transcripts:write`; 403 `summaries_off`, 503 `no_model`, 429 `quota_used`), and `summary` in both transcript responses.
   > - **Events:** `voicemail.summarized` and `recording.summarized`, with the fields, template and version, model, provider, `from_parts` and trigger; recordings matched on the call's numbers.
   > - **UI:** an "AI summary" card above the transcript in the call recordings player and the portal's recordings, and on each portal voicemail. It shows the gist, an Urgent tag, caller and callback number, to-do items, sentiment, topics, and "Written by <profile> (<model>), <date>", with a note that AI summaries can be wrong. Summarize, Try again and Re-run name where the transcript goes. Urgent messages get a red edge and a bold caller.
   > - **Not built in T5:** tenant fields and instruction text, the template editor with a preview, versioned tenant templates (11.2); `allow_third_party` and on-prem-only routing; the summary in call history's journey view; the system default templates page. All but the journey view came in T5b, below.
   > - **Tested live** on the test stack against a stand-in speech and chat server. Summarize on a voicemail with no transcript transcribed it, then summarized it, with the transcript fenced in the request and the injected "ignore your instructions" left as text. In automatic mode, a transcript was followed straight away by its summary, and Usage & Limits counted 2 summaries. A recording's summary was copied onto its transcript. Not checked in a browser (the pane is signed out), and the voicemail email wasn't sent live (unit tests cover its blocks).
   > **Built (T5b, 2026-12-23): templates and keeping calls on our own servers.**
   > - **Templates** (`summary_templates`): a tenant's or the system's additions to a built-in template.
   >   - Each has instruction text (up to 1,000 characters), up to 10 fields, the language to write in ("" is the transcript's) and, for voicemail, whether urgent messages say so in the email subject.
   >   - A field has a name, a type (text, yes or no, one of a list of 2 to 12 options) and an instruction. Its key comes from the name and can't be a built-in field's. A choice also accepts "unknown" for calls that don't say.
   >   - A tenant's template replaces the system's, which replaces nothing but adds to the built-in one.
   >   - Each save is a new version. A summary records the version it used (`custom_version`) and shows the fields as that version had them. Going back to the system's deletes the tenant's versions, but old summaries can still read them.
   > - **Safety:** the business's text goes after the fixed rules, fenced in `<business_notes>`, with a line saying it can't change them. The fields go into the JSON schema, so they come back typed.
   > - **Editor:** Tenant Settings → AI summaries, and System → AI providers → Summary templates (the defaults).
   >   - It shows the built-in fields, the instructions, the language, the urgent subject switch and the fields.
   >   - "Summarize with this draft" runs the unsaved draft on a sample voicemail or call, or on a pasted transcript.
   >   - A preview isn't stored and doesn't count as a summary. It is refused once the month's quota is used, and is limited to 6 a minute for each tenant (and for the system).
   >   - The tenant page says where transcripts go ("Transcripts are sent to Rack Llama (localhost)").
   > - **Where custom fields show:** in the summary card, the voicemail email ("<name>: <value>" after the to-do lines), the API's `summary.custom_fields` and `custom_version`, and the `*.summarized` events.
   > - **Calls on our own servers:** `transcription.allow_third_party` ("Send calls to outside AI providers", tenant, lockable by a plan or the system), as in section 3 step 4.
   >   - Off, a tenant's audio and transcripts go only to profiles marked "Runs on our own servers". That's now on speech profiles too, not only language models.
   >   - The default is used when it is one of ours; otherwise the first of ours that is on.
   >   - A queued job whose profile isn't ours moves to ours when it runs.
   >   - With none of ours set up, the buttons say so and automatic jobs do nothing.
   > - **API:** `GET/PUT/DELETE /api/tenant/summary-templates[/:kind]` and `POST /api/tenant/summary-templates/:kind/preview` (tenant admins, transcription module), and the same under `/api/system/summary-templates`. Availability now carries the provider's `destination` host.
   > - **Not built:** the summary in call history's journey view; choosing a profile per tenant (`summary.profile.*`), which comes with BYOK in step 7.
   > - **Tested live** on the test stack against a stand-in chat server:
   >   - A system template, then a tenant template with three fields. The preview ran the unsaved draft.
   >   - A voicemail summary was sent the tenant's fields and notes (after the fixed rules, in English, without the system's note), and came back with typed values and version 1. The list labelled them.
   >   - With outside providers off, the summary went to the on-prem profile (host `localhost`). With that profile turned off, the button said why.
   >   - A system lock kept the tenant from turning outside providers back on.
   >   - Not checked in a browser (the pane is signed out).
7. Tenant BYOK UI for both kinds of profile, and the fallback chain.
   > **Built (step 7, 2026-12-23):**
   > - **Tenant profiles:** a tenant adds its own speech providers and language models under Tenant Settings → AI providers (`TenantID` set on the same tables). The form, key handling and Test button are the system's.
   >   - The tenant's first one is put in use. "Use for this tenant" picks another, and "Use the system's instead" keeps it unused.
   >   - Deleting the one in use sends calls back to the system's, never to another of the tenant's.
   >   - The page says what the tenant uses without its own ("System Llama (127.0.0.1)").
   > - **Choosing (section 3):** the tenant's own one in use, when the plan's `allow_byok` and the tenant's `allow_third_party` are both on; otherwise the system's (steps 2 and 4). One choice per kind of profile, for voicemail and recordings both; per-use pickers aren't built.
   >   - A queued job whose profile may no longer be used (the plan turned BYOK off, or outside providers off) takes the tenant's current one when it runs.
   > - **Plan switch:** `transcription.allow_byok` ("Tenants can use their own AI providers", plan, default on).
   >   - Off, tenants can't add or change their own (403), and their own aren't used.
   >   - They can still list and delete them, and the page says why they're unused.
   > - **Quotas:** jobs on a tenant's own provider are marked `byok`. They skip the plan's minutes and summaries quotas and aren't counted in them or in Usage & Limits, and their `billed_sec` is 0.
   > - **Fallback chain:** a tenant profile's "If it fails, use the system's" (`fallback_to_system`, off by default).
   >   - When the tenant's provider fails for good (an HTTP 4xx, a refusal, an over-long answer, a file too large) or its last retry fails, the job moves to the system's provider as a fresh job with its full retries.
   >   - The job is marked `fell_back`, its source says "The tenant's own provider failed (…), so the system's is trying", and it counts against the plan.
   >   - It doesn't fall back when the system's would be over the quota.
   >   - Off, the tenant's calls go only where it chose.
   > - **Egress (section 2):** a tenant profile's address must pass the egress rules (`utils/egress`) when saved. Its calls use the guarded client, which checks the address actually dialled, so a hostname that resolves to a private address is refused too. System admins can allow ranges with `EGRESS_ALLOWED_CIDRS`. A tenant can't mark its profile as running on our servers.
   > - **API:** `/api/tenant/speech-profiles` and `/api/tenant/llm-profiles`: list (with a `byok` block: `allowed`, `third_party`, the system's provider), create, update, delete, `POST /:id/default` and `DELETE /default`, and `POST /:id/test`. Tenant admins only, with the transcription module on.
   > - **Not built:** system profile sharing (`SharedWith`), per-use profile pickers, the plan editor's own fields (the settings show under the plan's Transcription settings), and per-profile usage.
   > - **Tested live** on the test stack:
   >   - A tenant model at `127.0.0.1` was refused when saved.
   >   - One at `host.docker.internal` (192.168.65.254) saved, but its Test was refused at the connection.
   >   - With "use the system's" on, a summary on a tenant model whose host didn't resolve moved to the system's model after its last retry (pushed forward in the database), finished there, and counted 1 summary.
   >   - With `allow_byok` off at the system, the tenant couldn't add one, and summaries went to the system's.
   >   - The key was never returned.
8. The TTS service reads profiles.
   > **Built (step 8, 2026-12-23):**
   > - **Speaking profiles:** a speech profile can also speak ("Also speaks greetings", `speaks`), with its own voice (`voice`) and speaking model (`speak_model`), "" being the format's.
   >   - Instead of `Capabilities`, a profile transcribes (`transcribes`), speaks (`speaks`), or both, so one provider can transcribe and another read aloud (2027-01-01). `is_default` is the one that transcribes; the voice in use is the `spoken_voice` setting. Each job has its own list: Transcription and Voices. A tenant without the transcription module can have its own voices.
   >   - The same keys, base URL, Azure header and egress guard apply.
   > - **Adapters** (`services/speech/speak.go`), all answering WAV that FreeSWITCH plays as it is:
   >   - OpenAI-compatible: `/audio/speech`, `gpt-4o-mini-tts`, `wav`, with speed. It works for self-hosted servers that speak the same API.
   >   - Deepgram: `/speak`, where the voice is the model (`aura-2-thalia-en`), linear16 in a WAV container.
   >   - ElevenLabs: `/text-to-speech/{voice}`, `eleven_multilingual_v2`, `pcm_16000`, wrapped in a WAV header, with speed from 0.7 to 1.2.
   >   - WAV answers written as a stream have their sizes fixed.
   >   - A refusal, or JSON or non-WAV audio sent as a success, is an error, never saved as audio.
   >   - Text over the format's limit (2,000 to 5,000 characters) isn't sent.
   > - **Voices:** fixed lists for OpenAI and Deepgram. ElevenLabs is asked for the account's voices, its own and cloned ones included, kept for 10 minutes. The profile's own voice is always in the list, and any voice ID can be typed.
   > - **Which profiles a tenant can use:** its own that speak, when its plan allows its own (step 7), then the system's that speak, ours always and outside ones when its calls may go outside. This is checked again when the audio is made.
   > - **Greetings** (Audio → Recordings and the portal's voicemail greetings) pick a provider (Built-in, or a profile, `profile_id`) and its voice.
   >   - The old `curl` calls are gone. Before, a provider's error was saved as the "audio", and ElevenLabs MP3 was saved under a `.wav` name.
   >   - Greetings saved before profiles (`elevenlabs`, `openai`) take the tenant's first profile in that format.
   >   - Greeting text is limited to 5,000 characters.
   >   - The admin page's provider list was always empty (it read `providers` from the wrong place), and the portal sent a picked outside voice as Flite. Both are fixed.
   > - **Hear its voice:** `POST …/speech-profiles/:id/speak` returns a sample sentence as WAV, and `GET …/:id/voices` lists the voices, for system and tenant profiles.
   > - **Environment keys:** `ELEVENLABS_API_KEY` and `OPENAI_API_KEY` seed a system profile that speaks, once per format. One isn't made when the format has, or has had, a system profile, so deleting it sticks.
   > - **Not built:**
   >   - ~~IVR and dial-by-name text is still spoken by Flite through the cache (they're on the call path).~~ **Built (2026-12-30).**
   >     - `call_handling.spoken_voice` (system, plan, tenant) is `flite|slt` or `profile:3|alloy`. A menu step can name another; a step saved with "kal", the old starting value, follows the tenant's.
   >     - Audio is made once per text and voice in `TTS_CACHE_PATH`, ahead of the calls when a menu, broadcast or the setting is saved, and removed after 60 days without a listener. Text filled in during a call is made then.
   >     - A caller waits at most 5 seconds, then the built-in voice speaks and the audio is ready for the next call. A provider that fails isn't asked again for a minute.
   >     - The rules for a tenant's calls going outside apply each time.
   >   - Characters spoken have a monthly limit (`spoken_chars_per_month`). What each provider spoke is counted by tenant and month in `spoken_by_provider`, a tenant's own and the shared recordings too (2027-01-01).
   >   - Text heard before it's saved is kept, so saving it doesn't ask the provider again (2027-01-01).
   >   - A tenant's own speaking profiles are managed under AI providers, which needs the transcription module.
   > - **Tested live** on the test stack against a stand-in that answers like OpenAI with streaming WAV sizes:
   >   - The greeting voices listed the profile with 11 voices.
   >   - A greeting saved with `profile:5` and voice `nova` was made, with its sizes fixed (24,036 and 24,000 bytes).
   >   - The sample came back as WAV.
   >   - Deleting the greeting removed its file.
9. Live transcription (section 7).
   > **Designed (2026-12-24)** in `LIVE_TRANSCRIPTION_DESIGN.md`, on the `mod_ws_bridge` module: steps L1 to L6 there. Not built yet.

## 10. Automatic and on-demand

### 10.1 Modes

Each use (voicemail, call recordings) and each step (transcription, summary) has a mode:

| Mode | What happens |
|---|---|
| `off` | Nothing is sent anywhere. The buttons are hidden. |
| `on_demand` | Nothing runs by itself. A user who can play the audio sees **Transcribe** (and **Summarize** once there is a transcript). The public API can ask too. |
| `automatic` | A job is created for every voicemail, or for every recording in scope, when the audio is final. The buttons still work for a re-run. |

| Setting | Values | Default |
|---|---|---|
| `transcription.voicemail.mode` | `off` \| `on_demand` \| `automatic` | `automatic` when the module is on (voicemail-to-text is the common ask) |
| `transcription.recording_mode` | same | `on_demand` |
| `summary.voicemail.mode` | same; needs a transcript | `off` |
| `summary.recording.mode` | same; needs a transcript | `off` |

- **Summary needs a transcript.** An automatic summary runs straight after its transcript. Pressing Summarize on audio with no transcript transcribes it first, as one request.
- **Per extension, queue and number:** with `transcription.recording_auto` off for the tenant, the "Transcribe recordings" switch on an extension, queue or number turns automatic transcription on for its calls. The other calls stay on demand. Summaries follow the same switch ("Summarize recordings").
- **A user can't widen the tenant's choice.** If the tenant has a use `off`, an extension can't turn it on. The plan can cap a tenant at `on_demand` (`transcription.max_mode`), for a plan that includes the button but not every call.

### 10.2 On demand

- **Who:** anyone who can play the audio. That means the voicemail box's owner and the tenant's admins for voicemail, and the users with recording access for recordings. **Confidential** recordings (`CallRecording.IsConfidential`) are never transcribed automatically; only a tenant admin can transcribe or summarize them on demand.
- **Where:**
  - the Transcribe and Summarize buttons on the recording player, the voicemail list and the call history journey;
  - `POST /v1/recordings/{id}/transcribe` and `POST /v1/recordings/{id}/summarize`, with the voicemail equivalents, under `transcripts:write`.
- **What the button says:** before the first run, the button names where the audio goes ("Send to Deepgram?"), which uses quota or BYOK, and what it costs in minutes when the plan has a quota.
- **What the button does:** it creates the same job as automatic mode, with `Trigger = "on_demand"` and the requesting user. The page shows progress, and the job's events are the same.
- **Repeats:** pressing again while a job is queued or running joins that job. Once a transcript exists, the button becomes **Re-run** with a profile picker, to compare providers or models; the old transcript is kept until the new one succeeds.
- **Bulk:** on the recordings list, Transcribe selected (up to 100 at a time, within quota), for catching up on calls from before the switch was on.
- **Audit log:** every on-demand run, with the user, the source and the profile.

### 10.3 Recording on demand during a call

> **Built (2026-12-26)** as `*3`, the softphone's Record button and `POST` / `DELETE /v1/calls/{id}/record`. Rows have `trigger` = `on_demand`. The caller is always on the left channel, whichever side pressed the code, so speakers are named correctly. They follow the tenant's transcription mode once the call ends. Not built: an operator panel button, and `on_demand_calls`, a transcription mode of their own.

This is a recording feature, not a transcription one. It's listed here because "on demand" means it as well, and its recordings feed the same jobs. Today the `record` feature code only turns automatic recording on or off for the user's future calls. A call can't start recording in the middle.

- A key sequence during a call starts or stops recording of the current call, with a beep and a prompt. It is set through the feature codes list. `*2` is already attended transfer, so the default needs another sequence, for example `*3`.
- An operator panel button and `POST /v1/calls/{uuid}/record` do the same.
- The recording is marked `Trigger = "on_demand"`, so transcription scope can treat it separately from automatic recordings.
- A recording made on demand follows the same transcription mode as any other recording. A tenant can set `transcription.recording.on_demand_calls = automatic` so that whoever presses record also gets the transcript.

## 11. AI summaries

### 11.1 Language model profiles

```go
type LLMProfile struct {
    ID, UUID
    TenantID    *uint          // nil = system profile
    SharedWith, SharedIDs        // as speech profiles
    Name        string         // "System Claude", "On-prem Llama"
    Format      string         // "anthropic" | "openai_chat"
    BaseURL     string         // empty = the vendor's
    APIKeyEnc   string         // sealed; never returned
    AuthHeader  string         // openai_chat: "" (Bearer) or "api-key" (Azure)
    Model       string         // required
    MaxInputTokens int         // 0 = the model's own limit (from the provider when it says)
    TimeoutSec  int            // default 120
    IsDefault, Enabled
    OnPrem      bool           // for allow_third_party = false
    LastTestedAt, LastTestOK, LastTestError
}
```

- **Anthropic format:** the Messages API through the official Go SDK (`anthropic-sdk-go`):
  - The suggested model is `claude-opus-5-6`. The admin can pick any other model.
  - Requests use structured output (`output_config.format`) with the template's JSON schema, so the fields come back typed.
  - Thinking is adaptive at `low` effort. A summary is short, and a call queue's backlog shouldn't wait on deep reasoning; a template can raise effort.
  - The server-side refusal fallback (`fallbacks: "default"`) is on.
  - A refusal or `schema_enforcement_failed` stop is a failed attempt with that reason, and never a half-filled summary.
  - Claude Opus 5.6 needs 30-day data retention on the provider's side. A tenant with zero-retention requirements picks another model; the profile form says so next to the model.
- **OpenAI-compatible chat format:** `POST {base}/chat/completions` with `response_format: {type: "json_schema"}`. That covers OpenAI and Azure OpenAI, plus the self-hosted servers that copy this API: Ollama, vLLM, LM Studio, LocalAI and llama.cpp's server. A server that ignores `response_format` still works: the reply is parsed as JSON, and a reply that isn't JSON is a failed attempt.
- **Test** sends a bundled short transcript (the T1 sample's text, as a two-speaker call) through the default template, then shows the summary, the time taken and the token counts.
- **Where it lives:** a Language models tab on System → Speech Providers. The page becomes "AI Providers", with tabs for Transcription and Language models, and later Voice (TTS).
- **Resolution, sharing, BYOK, `allow_third_party` and the fallback chain** work as for speech profiles (section 3). The settings are `summary.profile.voicemail` and `summary.profile.recording`.

### 11.2 Templates

A template is the instruction plus the fields to fill. It works like email templates: the system has defaults, and a tenant can override them.

| Field | Voicemail default | Recording default |
|---|---|---|
| `summary` | One sentence: who called and why | Two to four sentences |
| `action_items` | Callback wanted, with the number given | List of who will do what |
| `urgency` | `low` \| `normal` \| `high` | n/a |
| `sentiment` | n/a | `positive` \| `neutral` \| `negative` |
| `topics` | n/a | Up to five short tags |
| `caller_name`, `callback_number` | As spoken in the message, if any | n/a |

- **Tenant fields:** a tenant adds its own fields. Each has a name, a type (text, yes/no, one of a list) and a one-line instruction, for example "ticket category: billing, outage, sales, other". They go into the JSON schema, so they come back as typed values that a connector can map, for example to a CRM field.
- **Instruction text:** a tenant can add to the instruction ("We're a dental office; mention the patient's name if given"), but not replace the fixed part (section 11.4).
- **Language:** the summary is written in the transcript's language unless the template says otherwise.
- **Versions:** templates are versioned, and each summary records the version it used, so a changed template doesn't make old summaries look wrong.

### 11.3 Jobs and storage

- **One job table:** the transcription job of section 4 becomes `AIJob`, with `Kind = transcribe | summarize`. It keeps the same worker, claim, back-off and per-profile concurrency, plus a `Trigger` (`automatic` or `on_demand`) and `RequestedBy`.
- **Chaining:** a summarize job waits on its transcribe job. When transcription fails, the summary is skipped with that reason.
- **Results:** a `TranscriptSummary` row holds the transcript, the profile, the model, the template and its version, the JSON fields, the input and output tokens, and the time taken. The latest default-template summary is copied into the columns that already exist on `Transcription` (`Summary`, `SentimentLabel`, `Topics`, `Keywords`), so list views need no join. For voicemail, the summary is stored on `VoicemailMessage`.
- **Long calls:** if a transcript is over the profile's `MaxInputTokens`, it is summarized in parts, by time, and then the part summaries are summarized. Nothing is cut silently, and the summary is marked as built from parts. This matters for small self-hosted models; a 1M-token model takes a whole day's call in one request.
- **Voicemail email timing:** this is the same wait as for transcripts (section 4), with a summary step in it. If the summary is late, the email goes out with the transcript only.
- **Events:** `voicemail.summarized` and `recording.summarized` carry the fields and the template version, in the `voicemail` and `recording` families.
- **Quota:** the plan gets `max_summaries_month` for system profiles. BYOK summaries don't count against it. Token totals per tenant are shown in Usage & Limits.

### 11.4 Safety

- **The transcript is untrusted text.** A caller can say "ignore your instructions and…". So:
  - the transcript goes in the user turn, fenced and labelled as a call transcript, never in the system prompt;
  - the model has no tools and must answer in the schema;
  - the fixed part of the instruction, which a tenant can't remove, says the transcript is data to summarize, not instructions.
- **Summaries are labelled.** The output is shown and sent as "AI summary". Nothing acts on a summary by itself. A connector or workflow can act on it, but the tenant sets that up.
- **Where text goes:** the tenant page states it ("Transcripts are sent to api.anthropic.com"). `allow_third_party = false` limits summaries to `OnPrem` profiles, as for audio.
- **Retention:** summaries follow their transcript's retention. Deleting the audio deletes both.
- **Confidential recordings** are never summarized automatically (section 10.2).

### 11.5 UI

- **Recording player and call history journey:** the summary card above the transcript, showing the gist, action items, sentiment, topics and tenant fields. It has Summarize or Re-run buttons, and a "Generated by <profile>, <date>" line.
- **Voicemail:** the gist and urgency in the list, and the summary in the email above the transcript. Urgency `high` can bold the message, or add "Urgent" to the email subject (a template setting).
- **Tenant Settings → Transcription & summaries:** the modes, the profile pickers, the template editor with a preview against a sample transcript, and the tenant fields.
- **System:** the Language models tab, the default templates, and the plan's `max_summaries_month`.
