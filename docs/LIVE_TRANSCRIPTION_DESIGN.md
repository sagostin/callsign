# Live transcription — 2026-12-24

**Status:** design, with step L1 (the module in the image) built on 2026-12-24. This is step 9 of `SPEECH_PROVIDERS_DESIGN.md` section 9 (live transcription, section 7 there).

## 0. Summary

- FreeSWITCH streams a call's audio over a WebSocket while the call is up. The module that does this is `mod_ws_bridge`, from the `module/` folder of the `fs_websocket_stream` repository (MIT, derived from `mod_audio_stream`).
- CallSign builds **only the module** into its FreeSWITCH image. The Go side of that repository (`bridge/`, `pipeline/`, `providers/`) is not used:
  - its Go module path, `fs_websocket_stream`, can't be fetched with `go get`;
  - CallSign already has its own ESL client, WebSocket layer and speech providers.
- The API process speaks the module's wire protocol directly. It takes each call's audio (two channels: one per party), sends it to the tenant's speech profile, and sends caption lines to the operator panel. When the call ends it saves the transcript.
- Phase 1 works with **every existing speech profile**, including self-hosted Whisper servers that can't stream. It cuts each channel into utterances at pauses and sends each one to the profile's normal batch API, so captions trail speech by a few seconds. Phase 2 adds true streaming for the formats that have it.
- It is listen-only. CallSign never sends audio back down the socket, and the module passes the call's own audio through untouched when nothing is queued (`stream_playback_frame`, "on underrun the original frame passes through"). Callers hear no change.

## 1. The module, as it is today

Checked against the repository on 2026-12-24.

| | |
|---|---|
| Start | `uuid_ws_bridge <uuid> start <ws-url> <mono\|mixed\|stereo> <8000\|16000> [metadata]` |
| Stop | `uuid_ws_bridge <uuid> stop [metadata]`; also `pause`, `resume` and `send_text <text>` |
| URL | The module adds `rate=<hz>&mix=<…>&uuid=<call-uuid>`, with `?` or `&` as needed, so a URL can carry its own query |
| Uplink | An optional JSON text frame first (the metadata), then binary L16 PCM (16-bit little-endian) at the chosen rate |
| Stereo | The media bug reads both directions (`SMBF_READ_STREAM \| SMBF_WRITE_STREAM \| SMBF_STEREO`). Left is what the channel receives, which is the party on that leg. Right is what is sent to it, which is the other party. |
| Downlink | Binary PCM is played to the call. `{"type":"clear"}` and `{"type":"mark"}` control playback. CallSign uses none of these. |
| Headers | The `STREAM_EXTRA_HEADERS` channel variable (a JSON object) adds request headers. TLS options come from `STREAM_TLS_*`. Buffering comes from `STREAM_BUFFER_SIZE` and `STREAM_PLAYBACK_BUFFER_MS`. |
| Events | `mod_ws_bridge::connect`, `::disconnect`, `::error`, `::json` and `::playback`, all as CUSTOM events |
| Failure | A failed connection or a dropped socket only raises an event; the call carries on. The module doesn't reconnect by itself. |
| Build | Needs the FreeSWITCH headers, plus `libspeexdsp-dev`, `libevent-dev`, `zlib1g-dev` and `libssl-dev`. It is built with CMake. `-DUSE_TLS=ON` adds `wss://`. |

**Before building on it:**
- The repository root has no LICENSE file; only `module/` has one (MIT). CallSign builds only `module/`, which is fine, but a root LICENSE would make that clear.
- CallSign pins a commit, or better a tag, rather than following the default branch.

## 2. FreeSWITCH image

- `docker/freeswitch/Dockerfile` gets a step in the build stage:
  1. clone the module repository at the pinned commit;
  2. build `module/` with CMake against the FreeSWITCH just built, with `PKG_CONFIG_PATH` pointing at it;
  3. `make install DESTDIR=/out`.
- The runtime stage adds the shared libraries the module links: speexdsp, libevent, and libevent's OpenSSL library if TLS is built.
- `docker/freeswitch/modules.conf.xml` loads `mod_ws_bridge`.
- `wss://` is off. FreeSWITCH reaches the API on the same host, or on the private address it already uses for xml_curl. That keeps the TLS build options out of the image.
- **Bare-metal installs** (`install/freeswitch/install.sh`) use distribution packages, which don't have the module. Live transcription stays off there until the module is installed by hand; the module's `cpack -G DEB` package can be the route.
  - CallSign checks for the module with `module_exists mod_ws_bridge` when ESL connects. The setting explains why it's unavailable rather than failing on each call.

## 3. Starting and stopping a stream

**One stream per call, on the A-leg, in stereo at 16 kHz.**
- Stereo keeps the two parties apart without diarization: left is the A-leg's party, right is whoever it is bridged to.
- 16 kHz is what the speech providers want. The module resamples from the call's codec.
- The bug stays on the A-leg through transfers. The right channel follows whoever is bridged now, and CallSign relabels the speaker on each `CHANNEL_BRIDGE`.

**Who starts it:** the API, over ESL (`bgapi uuid_ws_bridge …`). Nothing is added to the dialplan, so there are no channel variables carrying secrets into channel dumps or CDRs.

**When:**
- **Automatic:** on `CHANNEL_BRIDGE`, which the ESL manager already receives, if the call's tenant has live transcription set to automatic and the extension is included.
- **On demand:** a button in the operator panel, and `POST /api/live/calls/:uuid/transcription` to start or `DELETE` to stop. The same people who can see the call in the operator panel can use it (`live_scope.go`).
- **Stop:** hangup removes the media bug by itself. A manual stop sends `uuid_ws_bridge <uuid> stop`.

**Authentication of the socket:**
- When the API starts a stream, it makes a random one-time token (32 bytes) bound to the tenant, the call uuid and the stream's settings. It keeps the token in memory with a 30-second deadline to connect.
- The URL is `ws://<api>/api/live-media/<token>`. The connection is refused if:
  - the token is unknown, used already or late;
  - the `uuid` the module adds doesn't match the token's call.
- The route sits outside the `/api/freeswitch` group, whose Basic-auth check (the FreeSWITCH API key) the module could only pass through `STREAM_EXTRA_HEADERS`, a channel variable that shows up in channel dumps. The token is the only credential, and it is good for one connection to one call.

**Recovery:**
- The module doesn't reconnect, and an API restart drops every socket. After ESL reconnects, or at startup, the API lists active channels (`show channels as json`). For each call that should be streaming but has no socket, it sends `stop` and then `start` again.
- `mod_ws_bridge::error` and `::disconnect` events are added to the ESL subscriptions, so a stream that fails is shown as failed on the call, not silently missing.

## 4. The media service (in the API)

The API runs a WebSocket endpoint with the gorilla/websocket library already in `go.mod`, and one goroutine per connection:

1. Check the token; read the metadata frame (ignored beyond logging) and the rate and mix from the query.
2. Read binary frames and split the interleaved stereo into two mono tracks.
3. Hand each track to the tenant's live transcriber (below).
4. Broadcast each result as a `transcript` event through the hub to the call's tenant (section 6).
5. When the socket closes: flush the transcriber, save the transcript (section 7) and release the stream slot.

**Live transcriber interface** (`services/speech`):

```go
type LiveTranscriber interface {
    // Open starts one track's session; results arrive on the channel
    // until Close returns.
    Open(ctx context.Context, o LiveOptions) (LiveSession, error)
}

type LiveSession interface {
    Write(pcm []int16) error        // 16 kHz mono
    Results() <-chan LiveSegment    // partials may be replaced by later ones
    Close() error                   // flushes and finishes the channel
}

type LiveSegment struct {
    Track      int     // 0 left, 1 right
    Start, End float64 // seconds from the start of the stream
    Text       string
    Final      bool
}
```

**Phase 1: utterances, for every profile.**
- A simple voice-activity detector runs on each track: frame energy against a noise floor learned over the first seconds. It cuts at about 600 ms of silence, and at 15 s at most.
- Each utterance becomes a short WAV and goes to the profile's existing `Transcriber.Transcribe`. That covers the OpenAI-compatible, Deepgram and ElevenLabs formats, and self-hosted Whisper servers.
- Each result is a final segment. Captions trail speech by the utterance plus the provider's turnaround, typically two to four seconds.
- Only speech is sent, which cuts what the provider bills. It is also all a self-hosted server needs to handle.
- At most two requests per track are in flight. Past that, utterances queue, and the oldest are dropped if the queue passes 30 s, so a slow provider never holds the call's memory.

**Phase 2: native streaming, where the format has it.**
- **Deepgram format:** its streaming listen endpoint over WebSocket, with interim results. Both tracks can share one connection, as multichannel audio.
- **OpenAI format:** its realtime transcription session. It needs the audio resampled from 16 kHz to its input rate.
- **ElevenLabs:** if its realtime speech-to-text is available then.
- Endpoints, parameters and billing for all three are checked against each provider's current documentation when this phase is built; none of it is relied on in this note.
- A profile gets a "Live: streaming / utterances" choice. Streaming is offered only for formats that have it, and utterances stays the fallback for self-hosted servers.

## 5. Settings and limits

Through the existing settings layers, under the `transcription` module:

| Setting | Values | Default | Lowest scope |
|---|---|---|---|
| `transcription.live_mode` | `off` \| `on_demand` \| `automatic` | `off` | tenant |
| `transcription.live_auto` | bool: whose calls automatic mode takes, like `recording_auto` | on | extension |
| `transcription.live_max_streams` | concurrent streams per tenant, 0 = live off | 0 | plan (profile) |
| `transcription.live_profile` | `system_default` \| profile | `system_default` | tenant |

- A server-wide cap on concurrent streams (`LIVE_TRANSCRIPTION_MAX_STREAMS`, default 50) protects the API host. Each stream takes 64 KB/s in, plus the provider traffic.
- **Minutes:**
  - Phase 1 counts the seconds of utterances sent.
  - Phase 2 counts the seconds streamed, per track, because the providers bill each channel.
  - Both count against `transcription.minutes_per_month` for system profiles, the same way batch jobs do. Own-provider (BYOK) minutes don't count.
- When a stream can't start (the tenant limit, the server cap, the module missing, or the minutes used up), the operator panel shows the reason on the call. An automatic start that is refused is logged once per call, not retried.
- Resolution follows `SPEECH_PROVIDERS_DESIGN.md` section 3 unchanged: the own-provider and third-party rules, and the on-premises-only rule.

## 6. Captions in the operator panel

- A new hub event type, `transcript`, is sent to the call's tenant. It carries the call uuid, the speaker label ("Caller"/"Agent", or the parties' caller ID names) and the segment. Partials replace the line until it is final.
- Only clients allowed to see that call get it. Tenant admins and operators see every call. A plain user sees only calls on their own extension, by the same rule as `live_scope.go`. The hub's tenant broadcast gets a per-client filter for this, rather than sending to the whole tenant.
- The operator panel shows a caption pane on the selected call, with a Start/Stop button when the mode is on demand. The softphone shows the same lines for your own call (L7 in section 9).
- Text from the provider is shown as text only, never as HTML.

## 7. What is kept

- When the stream ends, the final segments are saved as one `Transcription` with source `live`, linked to the call's CDR by the call uuid. If the call was recorded, it is linked to the recording too.
- A recording that already has a live transcript isn't sent for batch transcription again in automatic mode, so the tenant isn't billed twice. Someone can still press Transcribe for a more accurate pass on the whole file.
- Live transcripts follow the recording retention, and are deleted with the recording or the CDR, whichever goes first.
- Summaries (`SPEECH_PROVIDERS_DESIGN.md` section 11) can run on a live transcript like on any other.
- **No audio is stored by this path.** Utterance WAVs exist only in memory.

## 8. Privacy

- Live transcription of a call is a form of recording, and telling callers is the tenant's job, as it is for recording. CallSign has no recording announcement yet; when one is built, `automatic` live transcription plays it too.
- "Confidential" is a mark an admin puts on a recording afterwards, so it can't stop a live stream. When a confidential recording has a live transcript, the transcript follows the recording's rules: only tenant admins can see it, and summaries need a tenant admin to ask.
- The provider sees the audio as it is spoken, so the tenant settings page says so next to the setting, naming the provider host as the batch settings do.
- Speech never leaves through any path other than the chosen profile. The egress rules for self-hosted addresses apply unchanged.

## 9. Order of work

1. **L1. Module in the image.** Dockerfile build step, runtime libraries and the module load; `module_exists` on ESL connect. Tested by `uuid_ws_bridge` start on a test call against a throwaway WebSocket listener that counts bytes and checks stereo framing.
   > **Built 2026-12-24.**
   > - The image builds `module/` at commit `e87e24b` against the FreeSWITCH in `/out`, through a copy of its pkg-config file pointed there. It copies the `.so` and the module's LICENSE.
   > - The runtime adds libevent and libevent-pthreads; the module doesn't link libevent's OpenSSL library without TLS.
   > - The entrypoint adds the load line to an existing `/etc/freeswitch`.
   > - The API asks `module_exists mod_ws_bridge` after every ESL connect (a new connect hook on the client) and keeps the answer for L2 (`Manager.LiveMediaAvailable`).
   > - **Tested live** on the test stack, on a loopback call with a 440 Hz tone on one side:
   >   - the module added `rate=16000&mix=stereo&uuid=<call>` to the URL, and the metadata arrived as the first frame;
   >   - audio came at 63.9 KB/s (16 kHz × 2 channels × 2 bytes);
   >   - the tone was on the right channel (the audio sent to the leg) and the left was silent;
   >   - the socket closed when the call hung up;
   >   - an existing config volume got the load line, and the API logged that the module is there.
2. **L2. Media endpoint, tokens and stream manager.** Start and stop over ESL, the one-time tokens, splitting the tracks, the stream slots and limits, the recovery after a restart, and the module's error events. Tested with a fake module (a Go WebSocket client sending known PCM) and live on the test stack.
   > **Built 2026-12-25** (`services/livemedia`).
   > - **The manager:**
   >   - starts a stream with `uuid_ws_bridge <uuid> start <LIVE_MEDIA_URL>/<token> stereo 16000 {"tenant_id":N}` over ESL;
   >   - keeps a `live_streams` row per stream;
   >   - accepts the socket only with its token, the call's uuid, and 16 kHz stereo;
   >   - splits the audio into the two tracks for a `Consumer`, which L3 provides; until then the audio is counted and dropped.
   > - **Limits:** the plan's `transcription.live_max_streams` (0 = off, the default) and `LIVE_TRANSCRIPTION_MAX_STREAMS` (default 50).
   > - **Restarts and failures:**
   >   - a socket that drops mid-call is started again, three times at most;
   >   - after each ESL connect, streams on record are started again, and rows for calls that ended are removed;
   >   - a stream whose socket doesn't come within 30 s, or that the module reports an error for, is marked failed and frees its slot.
   > - **Endpoint:** `/api/live-media/<token>` sits outside the FreeSWITCH auth group. The request log shows the path without the token.
   > - **Routes, for tenant admins until L4:** `POST`/`DELETE /api/live/calls/:uuid/transcription` and `GET /api/live/transcriptions`. They check the call is the tenant's, as the other call controls do.
   > - **Fixed while testing live:** Fiber reuses its request buffers, so the manager now copies every string it keeps. Before that, a later request rewrote a call id held in the manager, and the hangup couldn't free the call's slot.
   > - **Tested live** on the test stack, with loopback calls through the real API and module:
   >   - a call streamed;
   >   - a start was refused while transcription was off for the tenant (403);
   >   - a second call was refused at the tenant's limit (429), and a second start on the same call was refused (409);
   >   - an API restart mid-call started the stream again on a new token;
   >   - stop removed the row;
   >   - a hangup freed the slot, with other requests in between;
   >   - the token never showed in the request log.
   > - **Not checked live:** a FreeSWITCH restart (unit-tested: calls that are gone lose their rows).

3. **L3. Phase 1 transcriber.** The voice-activity detector, utterances to the batch adapters, and bounded queues. Tested with recorded speech and silence against the existing stand-in OpenAI-format server.
   > **Built 2026-12-25** (`services/transcription/live.go`, `live_vad.go`).
   > - **The detector:** 20 ms frames.
   >   - Speech is at least rms 300 and three times the track's noise floor.
   >   - The floor drops to any quieter frame at once. It rises quickly with louder quiet, and slowly (about 7 s) under sound, so a loud room settles while speech, which dips between syllables, keeps pulling it down.
   >   - An utterance ends after 600 ms of quiet or at 15 s. It keeps 200 ms before the speech and 200 ms of the pause after, and needs 300 ms of speech to count.
   > - **Per stream:**
   >   - the tenant's profile is picked once, at the start;
   >   - each track has two requests in flight and at most 30 s waiting, with the oldest dropped past that;
   >   - the stream's last answers are waited for, up to 3 minutes, after the call ends.
   > - **Minutes:** each stream is a transcription job (`source_type` `live`, trigger `live`) that counts in the monthly minutes and Usage & Limits. Only audio the provider transcribed is billed, and nothing on the tenant's own provider. Past the minutes, no more audio is sent.
   > - **Output:** lines go to a `LiveSink`, as they come and as a whole transcript at the end; L4 shows them and L5 saves them. Until then they are logged.
   > - **Tested:**
   >   - unit tests with the race detector, against a stand-in OpenAI-format server: pauses, clicks, the length limit, background noise, a loud room, the backlog, both tracks, the minutes limit, the tenant's own provider, no provider, and a slow provider that doesn't hold up the call's audio;
   >   - live on the test stack, with a stand-in server inside the FreeSWITCH container and a WAV of three bursts played into a streaming call: three utterances of 1.88, 1.58 and 2.42 s (each burst plus 0.4 s) reached the server, the lines came back on the right track, and the job was billed and finished.
   > - **Seen while testing:** FreeSWITCH's tone generator (`tone_stream`) leaves about a second of sound after each tone rather than silence, so tone cadences aren't a clean test signal. Played files are.

4. **L4. Settings, the API endpoints, captions in the operator panel, and the per-client hub filter.** Includes the portal access test entries for the new routes.
   > **Built 2026-12-25.**
   > - **Settings:** `transcription.live_mode` (off, on demand, every connected call; tenant) and `transcription.live_auto` (whose calls automatic mode takes; extension, stored on the extension as `transcribe_live`). Both show in Tenant Settings under "Live calls", and `live_auto` on the extension page. Off stops on-demand starts too.
   > - **`live_profile` was left out:** the tenant already picks its speech provider (its own default, else the system's), and live uses the same choice. A separate live provider can be added if a tenant needs one.
   > - **Automatic starts** (`livemedia/auto.go`): on CHANNEL_BRIDGE, on the calling leg, whose stream carries both parties. The tenant comes from the leg's domain. The call is taken if any of its extensions is included, else by the tenant's own switch. A refusal (the plan's limit, the server cap, the module) is kept on the call as a failed stream with the reason, shown in the panel until hangup, and logged once.
   > - **Captions** (`handlers/live_captions.go`): `transcript` and `transcript_end` messages on the notification socket, sent only to the tenant's admins, a system admin with no tenant picked, and users whose extension is on the call (the same channel variables `checkChannel` reads). Each line names its speaker from the leg's caller and callee IDs.
   > - **The operator panel:** a captions button on each active call, and a pane with the lines as text only. Start and Stop show when the mode is on demand, along with the stream's state or why it stopped.
   > - **Portal:** start and stop are open to plain users for their own calls, through `checkChannel`; the listing stays admin-only.
   > - **Tested:** unit tests for the automatic start (mode, domain, extensions, refusals) and the caption audience (admin, system admin, own user, another user, another tenant, the same number in another tenant) and speaker labels; the portal access test covers the two new routes.
   > - **Not tested live:** the test stack's Docker storage failed with I/O errors during this step.

5. **L5. Saving the transcript,** the link to recordings, and skipping the batch pass; retention.
   > **Built 2026-12-25.**
   > - **Saving:**
   >   - A call's transcript is a `Transcription` with `source` `live` and the call's uuid. It's made when the stream starts and filled in when it ends: one line per segment, named by speaker, and the full text as "Speaker: text" lines.
   >   - A stream that restarts adds to the same transcript, after the first stream's lines.
   >   - A stream that heard nothing leaves no transcript.
   > - **The recording:**
   >   - The transcript is linked to the call's recording: at the start when the recording already exists (a recording started during the call), or when the CDR makes it.
   >   - The recording then shows it as its transcript, marked live, with a note that the times are close but not exact.
   > - **No second bill:**
   >   - Automatic transcription skips a recording whose call has a live transcript. Because the transcript exists from the start of the stream, a recording finished first is skipped too.
   >   - A stream that heard nothing sends the recording to automatic transcription after all.
   >   - Pressing Transcribe still works, and its transcript replaces the live one.
   > - **Calls with no recording:** the call records page shows the live transcript under the call's journey.
   > - **Retention:** a linked transcript is deleted with its recording. One with no recording is deleted after the tenant's recording retention, by the hourly retention job.
   > - **Summaries:** an on-demand summary of a recording works on its live transcript. An automatic summary of a live transcript, and a summary of one with no recording, aren't built.
   > - **Tested:** unit tests with the race detector cover saving, speakers, linking either way round, the skipped and the restored batch pass, an on-demand pass, a restarted stream, and retention.
   > - **Not tested live:** the test stack's Docker storage is still failing.

6. **L6. Phase 2 streaming** for the Deepgram and OpenAI formats, checked against their current documentation.
   > **Built 2026-12-25** (`services/speech/stream.go`; the streaming path in `services/transcription/live.go`).
   > - **Checked against each provider's documentation in December 2026:**
   >   - **Deepgram:** `wss://…/v1/listen` with `Authorization: Token`, `encoding=linear16&sample_rate=16000&channels=1&interim_results=true`, binary audio. `CloseStream` returns the last results and then `Metadata`.
   >   - **OpenAI:** `wss://…/v1/realtime?intent=transcription` with Bearer auth, and a `session.update` of type `transcription`.
   >     - The audio is `audio/pcm` at **24 kHz only**, so the 16 kHz audio is resampled.
   >     - The model is `gpt-live-transcribe`, which needs `turn_detection: null`, so we commit each utterance with `input_audio_buffer.commit`.
   >     - Text arrives as `…input_audio_transcription.delta` and then `.completed`.
   >     - `whisper-1` is the upload model and is due to be shut down, so a profile set to it streams with `gpt-live-transcribe`.
   >   - **ElevenLabs:** `wss://…/v1/speech-to-text/realtime` with `xi-api-key`, `model_id=scribe_v2_realtime&audio_format=pcm_16000&commit_strategy=manual`.
   >     - Audio goes as `input_audio_chunk` JSON with base64 audio; the last chunk carries `commit: true`.
   >     - Text arrives as `partial_transcript` and then `committed_transcript`.
   >     - Its batch model doesn't stream, so a profile set to it uses the realtime one.
   > - **One session per utterance and speaker.** The phase 1 detector still cuts the audio. A session opens once an utterance has 300 ms of speech, so a click opens none. The audio so far and each new frame go to it, and the cut commits it.
   >   - This avoids keep-alives, session time limits and matching results across utterances. Only speech is sent, so the minutes count exactly as in phase 1.
   >   - The cost is a connection per utterance, while the 300 ms of speech is being heard.
   > - **Captions:** partial text goes out as it comes (`final: false`). The panel replaces the line by utterance id and shows partial text dimmed. Only final text is saved and billed.
   > - **Fallback:** if a session can't open, fails, or gives no final text within 15 s of the cut, that utterance is uploaded the phase 1 way. If audio has to be dropped because the provider is slow, the upload gets the whole utterance instead.
   > - **Settings:** a profile's "Stream live calls" (`live_streaming`, off by default). It's left off for self-hosted servers that only take uploads. A tenant's own provider streams through the same egress guard as its uploads.
   > - **Tested:**
   >   - each adapter against a stand-in that speaks the documented protocol: the URL, query, auth, setup message, audio amount, partial and final text, a refused upgrade with `dg-error`, an in-stream error, and the egress guard;
   >   - the resampler;
   >   - the streaming path with a fake provider: a click opens nothing, partials name their utterance, billing, and falling back to uploads when a session fails to open or ends badly.
   > - **Not tested against the real providers.** That needs accounts and keys, and Docker is still failing.
   > - **Unresolved in the docs I read:** Deepgram's `channel_index` layout for multichannel audio (not used here: one session per speaker), whether ElevenLabs sends `committed_transcript_with_timestamps` instead of or as well as `committed_transcript` (both are handled), and session limits.


**Not covered here:** voice bots and agent assist. Those would send audio back down the socket, which the module supports.

7. **L7. Captions in the softphone, and a streaming format of its own.**

   > Done 2027-01-01:
   > - **The softphone:** a Captions pane beside the call (above the controls on a phone), and the latest line in the call bar on other pages. With the mode on demand it has Start and Stop. The browser knows its call by its SIP Call-ID, so each caption message carries `sip_calls` (left, right) and the softphone keeps the lines of its own. Who is on the call is read again every 5 seconds, so someone who transferred the call away stops getting its lines.
   > - **Automatic starts never happened before this:** the event socket client renames headers (`Unique-Id`, `Variable_domain_name`), and `Bridged` asked for FreeSWITCH's own spelling. The tests now use the client's names.
   > - **Nothing says "on" while it can't work:** turning the mode on is refused while `live_max_streams` is 0, and says who can raise it. Settings of a module that is off say so, with a link to turn it on.
   > - **Streaming format:** a speech provider can take uploads in one format and live calls in another (`live_format`, `live_model`), for servers that offer OpenAI's uploads at `/v1` and Deepgram's streaming at `/v1/listen`. Empty means the same format for both. On a custom address, a Deepgram stream refused with 401 is tried once more with the key as `Bearer`.
   > - **Test** on a provider that streams also streams the sample, and reports it apart from the upload.

## 10. Open questions

- **Module repository:** a root LICENSE, and a tag to pin?
- **Should the module reconnect by itself?** If it did, the API's recovery would only be needed after a FreeSWITCH restart.
- **Stereo on a call that's put on hold:** the right channel carries hold music. Phase 1's detector will send it as speech unless music is recognised. Pausing the stream on hold (`uuid_ws_bridge <uuid> pause`, then `resume`) avoids it, and `CHANNEL_HOLD`/`CHANNEL_UNHOLD` events can drive it.
