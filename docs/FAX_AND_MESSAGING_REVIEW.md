# Fax and messaging: review against gofaxserver and gomsggw, and a plan — 2026-12-21

**Status:** review and design. Nothing in this document is built yet.
**Related:** `docs/MESSAGING_CONNECTORS_DESIGN.md` (connectors, message format, numbers) and `docs/INTEGRATIONS_DESIGN.md` (connectors, `CallSign-Signature`, event outbox, egress). This document builds on both. Where it adds to or changes them, it says so (marked **Δ**).
**Reference repos** (read-only clones, Dec 2026): `sagostin/gofaxserver` (Go, FreeSWITCH + SpanDSP fax server) and `sagostin/gomsggw` (Go SMS/MMS gateway; its SMPP side was not reviewed).

---

## 0. Summary

**Fax today is a shell.** The data model and CRUD exist. The engine does not work end to end:

- There is no inbound path. Nothing in the dialplan reaches `rxfax`, and no destination type points at a fax box.
- Outbound uploads never save the file.
- The send step reports success as soon as FreeSWITCH accepts the `bgapi originate`.
- Box notifications are TODOs.

CallSign already contains code ported from gofaxserver and gofaxip. The plan is to finish that port the way gofaxserver works today: one ESL fax module, a policy engine stored in Postgres, a record for every attempt, and T.38 ⇄ G.711 gateway mode for ATAs. The difference is a **durable** queue in Postgres; gofaxserver keeps its queue in memory.

**Messaging works for Telnyx inbox use only.** Its main weaknesses:

- Webhook verification fails open, and the status endpoint is not verified at all.
- Inbound messages are not idempotent.
- The queue has no claim lease and no distinction between 4xx and 5xx responses.
- A late status can overwrite a later one.
- Nothing is delivered to tenant webhooks.

gomsggw has a mature routing model:

- number → client, with a per-number webhook that falls back to the client default;
- delivery records with a carrier message id, a status and a reason;
- carrier delivery-report mapping, including a fix for the race where a report arrives before its record;
- per-conversation ordering;
- STOP handling and auto-reply cooldowns;
- usage limits.

Its webhook delivery itself (Basic auth with the client's password, three retries held in memory) should **not** be copied. CallSign's design docs already specify something better: signed deliveries, a Postgres outbox and dead letters.

**Headline plan:**

| Phase | Fax | Messaging |
|---|---|---|
| **F0 / M0** — make what exists honest (small) | Save uploads and convert them. Track the real txfax result. Close the gateway scoping hole. Use storage that FreeSWITCH can read. | Fail closed on unsigned webhooks. Verify status webhooks. Make inbound idempotent. Lease queue items. Classify 4xx and 5xx. Make status changes monotonic. |
| **F1 / M1** — the core path | Inbound fax box (`rxfax`) through a new `fax_box` destination. Delivery to inbox, email and webhook. Durable job queue with attempt legs. | Adapter registry and per-connector URLs (connectors doc steps 1–2). Resolve the connector from the `from` number. Message records and status. |
| **F2 / M2** — devices and events | T.38 ⇄ G.711 bridging to ATAs and fax machines on extensions and devices, both directions. Policy engine and learning. Fax events. | Tenant webhook delivery through the integrations outbox (`message.*`). Dead letters, redeliver, per-conversation ordering. |
| **F3 / M3** — parity extras | Email-to-fax. Cover pages and Office conversion. CNG detection on voice DIDs. Retention. Drain. | Opt-out and HELP. Usage limits. Email delivery of SMS. `callsign_http` and `twilio_compat` adapters. |

**Licensing — check before copying anything (section 6):**

- gofaxserver is **GPL-2.0-only**; the file headers say "version 2", with no "or later".
- gomsggw is **GPL-3.0**.
- CallSign's `LICENSE.md` is the GPL-2.0 text, but `README.md` says MIT.
- CallSign already contains GPL-2.0 code: `api/services/fax/gofaxlib/*`, which comes from gonicus/gofaxip.

Settle CallSign's licence first. Until then, port *patterns* from gomsggw, not code.

---

## 1. What CallSign has today

### 1.1 Fax

| Piece | Where | State |
|---|---|---|
| Models: `FaxBox` (DID, header, notify emails/webhook, retention), `FaxEndpoint` (box/tenant/global × gateway/webhook/email, priority, `bridge`), `FaxJob` (status, result fields, `NextRetryAt`), `FaxPageResult`, `FaxNotificationLog` | `api/models/fax.go` | Good shape, close to gofaxserver's. `NextRetryAt` is never used. |
| Manager: in-memory maps, router goroutine, endpoint groups by type → priority, `retryWithBackoff` | `api/services/fax/manager.go` | Ported from gofaxserver `queue.go`. Retries sleep in goroutines and are **lost on restart**. |
| Outbound send | `manager.go:490` `processGatewayGroup` | Runs `bgapi originate … 'txfax <file>'` (`:540`), then **returns success as soon as the command is accepted** (`:555`) and records that "success" in the retry strategy. `job.Result` stays nil, so the final status is set to `failed` (`:443`) while the call may still be in progress. No SpanDSP events are read. |
| T.38 fallback | `services/fax/gofaxlib/softmodemfallback.go` | Five fallback levels kept in memory for each number pair (T.38+V.17 → … → G.711 without ECM). Lost on restart. It never receives real results (see above). |
| Endpoint resolution | `manager.go:262` | Box → tenant → global. A destination that is not a box DID (every outbound fax) falls through to **global** endpoints. |
| Send API | `handlers/fax_handlers.go:317` `SendFax` | Parses JSON fields (`fax_box_id`, `destination`) and **never reads an uploaded file**, so `FileName` is empty. The UI sends multipart `boxId`/`to`/`subject`/`file` (`ui/src/views/admin/FaxServer.vue:284`), so the box lookup fails before the file would matter. There is no document conversion: no ghostscript in `api/Dockerfile`. |
| Retry API | `fax_handlers.go:383` | Re-enqueues a job, but the file problem above applies. `faxAPI.cancel` (`ui/src/services/api.js:476`) calls a route that doesn't exist. |
| Endpoint scoping | `fax_handlers.go:147` `scopeFaxEndpoint` | Checks box and global scope correctly, but a tenant `gateway` endpoint may name **any** FreeSWITCH gateway, another tenant's or a system carrier's. The name is also pasted into the originate string unchecked (`manager.go:526-530`), and so is `CallerIdName`. Both are dialstring injection risks. |
| Webhook delivery of received faxes | `manager.go:569`/`:630` | Uses `egress.Do` (good). Base64 JSON, unsigned, retried in memory. |
| Email delivery | `manager.go:706`/`:852` | Sends with the tenant's SMTP settings and attaches the TIFF or PDF. A PDF is never produced. |
| Box notifications (`NotifyEmails`, `NotifyWebhook`) | `manager.go:1044` | Writes `pending` log rows and stops: `TODO` at `:1064` and `:1076`. |
| Storage | `manager.go:132` `TempDir: /tmp/callsign-fax` | Inside the API container. FreeSWITCH (a separate container) can't read it for `txfax`. Only `/var/lib/freeswitch` is mounted in both (`docker-compose.yml:101`, `:149`). |
| Inbound | — | **Missing.** `rxfax` appears nowhere. `models/destination_registry.go` has no fax type. FreeSWITCH loads `mod_spandsp` (`docker/freeswitch/modules.conf.xml:30`) with stock settings. |
| Devices | `models/device.go:106`, `:413` `T38Enabled` | Stored and editable, but **unused** by the directory and dialplan. |
| ESL plumbing to reuse | `services/esl/route/route.go`, `services/esl/service.go` | One outbound-socket listener that dispatches on `callsign_app`. A `fax` module fits here; gofaxserver uses the same pattern (`inline:socket … async full`). |
| UI | `FaxServer.vue` (inbox, sent, compose), `FaxBoxForm.vue` (box CRUD) | Compose doesn't work (above). Endpoints have no UI. Jobs have no live status. |

### 1.2 Messaging

| Piece | Where | State |
|---|---|---|
| Provider interface | `services/messaging/provider.go` | Good: send SMS and MMS, parse inbound and status, verify. Only Telnyx implements it. |
| Manager | `services/messaging/manager.go:70` | Ignores DB credentials and uses `Config.TelnyxAPIKey` for every row (`:78`). Already noted in the connectors doc. |
| Inbound webhook | `handlers/webhook_handlers.go:38` | Skips signature verification when the secret is empty (`:64`), so it **fails open**. Not idempotent: a Telnyx retry creates a duplicate chat message. Finds providers by probing ids 1–100. |
| Status webhook | `webhook_handlers.go:95` | **No verification at all.** Anyone can mark messages delivered or failed. |
| Status handling | `manager.go:316` `HandleStatusUpdate` | Overwrites the status unconditionally: a late `sent` can replace `delivered`. A report that arrives before `provider_message_id` is written is dropped (`:320`). |
| Queue | `services/messaging/queue.go` | Postgres-backed (good). Problems: `Find` then `Update` has no row lock or `SKIP LOCKED` (`:64`/`:101`), so two API replicas double-send. A crash leaves items stuck in `processing`. Every error is retried, including 4xx. Media must already have an `ExternalURL`; locally stored attachments are skipped. |
| Inbound routing | `manager.go:126` `RouteInboundSMS` | Exact `destination_number` match (no E.164 normalisation), then a shared or dedicated thread. Good base. |
| Numbers | `models.Destination.sms_*` (routing) and `models/messaging_number.go` (system inventory, `system_number.go:117`) | Two sources of truth. The connectors doc chose `Destination`. |
| Tenant webhooks for messages | — | None. |
| UI | `Messaging.vue`, `MessagingNumbers.vue`, `system/MessagingProviders.vue` | Inbox and number configuration. |
| Egress guard | `api/utils/egress` | Exists and is used by fax webhooks. Messaging has no tenant URLs yet. |

---

## 2. What the reference repos do well (adopt)

### 2.1 gofaxserver (fax)

| Practice | Where (gofaxserver) | Adopt as |
|---|---|---|
| **Gateway mode with `t38_gateway`.** The inbound leg sets `fax_enable_t38`, `fax_enable_t38_request` and `sip_execute_on_image=t38_gateway self nocng`, then bridges. The b-leg export carries the same variables when the far side is the carrier. Toward a tenant PBX or ATA the b-leg is plain G.711 with media hardening. Covers both directions: carrier→device (downstream) and device→carrier (upstream). | `gofaxserver/freeswitch_inbound.go:354-440`; `docs/TENANTS.md` "Transcoding/Bridge Mode" | F2 device bridging (4.4) |
| **G.711 toward non-carrier legs.** T.38 is offered only on upstream (carrier) legs. Tenant and local legs are G.711 only. | `freeswitch_inbound.go:443-470` | Default policy: offer T.38 toward a device only when `Device.T38Enabled` |
| **RTP hardening for G.711 fax legs** (`jitterbuffer_msec`, `rtp_jitter_buffer_during_bridge`), overridable per route | `freeswitch_inbound.go:46-90` `rtpMediaVars` | Fax-leg variable set (4.4) |
| **Synchronous txfax with event tracking.** `api originate {vars}… &txfax(file)` on its own connection, subscribed to `spandsp::txfaxnegociateresult/pageresult/result` and `CHANNEL_HANGUP`, so the result is real. | `freeswitch_outbound.go:396-490`, `:630-717` | Replaces `bgapi` in F0 |
| **Policy engine stored in Postgres.** `fax_policy_rules` (scope dst/src/pair, effect t38/ecm/v17 on/off, `applies_to` softmodem/bridge, manual or auto, expiry), resolved by specificity. Learns from failure signatures (negotiation count, bad rows, T.38 refusal), heals after N successes, and escalates within a retry chain. Flip-flop probing per pair, persisted. | `gofaxserver/faxpolicy.go` (`ResolveFaxPolicy:230`, `LearnFaxPolicyFailure:447`, `escalateRetryChain:597`); `docs/ARCHITECTURE.md` "T.38 / Fax Policy Engine" | Replaces CallSign's in-memory `RetryStrategy` (F2) |
| **One result row per leg** (`result_type` = reception, bridge, transmission, delivery, submission), so a job shows every attempt and delivery | `gofaxserver/faxjobresult.go:51` | `fax_attempts` table (3.1) |
| **Delivery semantics.** Endpoint types run in parallel; within a type, priority tiers fail over and the first success wins. Number scope shadows tenant scope as a group (never merged). | `queue.go:134`; `docs/TENANTS.md` "Endpoint Resolution" | Already ported; keep and document |
| **Retriable vs permanent.** Webhooks retry only on 408, 429 and 5xx. Email is **single attempt**, because a timeout after DATA can't be told apart from a failure, and a retry would send a duplicate fax. | `queue.go:685`, `queue.go:870-880` | Fax delivery workers |
| **Notify-only jobs.** Failed zero-page receptions and bridged calls go through the queue only to send notifications. Partial receptions are delivered and still marked failed. | `queue.go:240-260` | Inbound result handling |
| **Conversion that can't silently fail.** `gs -sDEVICE=tiffg3 -r204x196 -g1728x2156 -dPDFFitPage -dSAFER`, then a check that the output exists and isn't empty, because gs can exit 0 with no output. | `gofaxserver/tiff.go:95-135` | F0 upload conversion |
| **Rich conversion pipeline** (Office through LibreOffice, images through ImageMagick, PDF repair, merge, cover page, preview), each step under an exec timeout | `portal/internal/convert/*.go` | F3 |
| **Notifications.** A report PDF with a first-page thumbnail. A notify string with types `email_report`, `email_full`, `email_full_failure`, `webhook` and `webhook_form` (multipart). A tolerant parser that never drops the other segments when one is bad. | `gofaxserver/notify.go:481`, `:647-700`, `:1425` | Box notification settings (structured, not a string) |
| **Live tracker** of in-flight jobs (attempt n/m, waiting, endpoint) | `gofaxserver/faxtracker.go` | WebSocket events (4.6) |
| **Maintenance drain**: admit, track and wait for in-flight calls before a restart | `gofaxserver/drain.go` | F3 |
| **Temp-file sweeper and retention** (portal deletes sealed PDFs per org) | `gofaxserver/tempclean.go`; `portal/internal/retention/retention.go` | F3 retention worker (`FaxBox.RetentionDays` already exists) |
| **Inbound delivery to the portal is idempotent on `(org, job_uuid)`** | `portal/internal/api/handlers_inbound.go:176` | Inbox insert keyed by job UUID |

**Don't copy:**

- Retries held in memory with sleeping goroutines (`queue.go:304`).
- `mod_db`-style global state.
- The notify string format (use structured columns).
- Unsigned webhooks without an egress guard (fine for gofaxserver's admin-only config; not for CallSign tenants).
- Basic-auth API users.

### 2.2 gomsggw (messaging; SMPP skipped)

| Practice | Where (gomsggw) | Adopt as |
|---|---|---|
| **Routing model**: `Client` (tenant-like) owns `ClientNumber`s. Each number has an optional `WebHook` and a `Carrier`; webhook resolution is number → client `DefaultWebhook` → fail with a recorded reason. | `clients.go:12-77`; `router.go:291-315` | Matches the connectors doc's per-number connector and `sms_delivery`. Add a per-number subscription filter (5.3). |
| **Carrier registry**, with inbound routed by carrier UUID in the path (`/inbound/{carrier_uuid}`) and credentials encrypted in the DB | `carrier.go`; `web_server.go:1890` `webInboundCarrier` | Already the connectors doc design (§2); confirms it |
| **Delivery records** with `status` (sent / delivered / failed / rejected), `status_reason`, `retry_count`, `carrier_msg_id` (indexed), `delivery_method`, failover client | `msg_records.go:60-85`; `ops.go:13-16` | `messages` status columns and `message_events` (5.2) |
| **Carrier delivery reports**: map each carrier's vocabulary to final statuses (`telnyxFinalStatus`, `twilioFinalStatus`); put a status callback URL on every send; **retry applying a report that arrives before the record exists** (0 s, 2 s, 5 s, 15 s) | `carrier_status.go:13-136` | Adapter `MapStatus` and the early-status buffer (5.4) |
| **Per-conversation ordering**: one message in flight per (from, to) until it is acknowledged, then release the next | `convo.go:9-60`, `:218` | Outbound claim rule (5.5) |
| **STOP handling and auto-reply** with a cooldown per (from, to), with an `IgnoreStopCmdSending` override | `router.go:185-220`; `clients.go:97-103` | Connectors doc §4, plus cooldown |
| **Usage limits** per client and number (burst, daily, monthly; SMS and MMS separately; optionally inbound too), counting only rows that count toward usage | `clients.go:53-66`, `:84-95`; `msg_records.go:86` `usageCountable`; `docs/usage_limits.md` | Plan limits (M3) |
| **Per-number email delivery** of inbound SMS and MMS (addresses, mode) | `email.go`; `web_server.go:1748` | **Δ** a fourth `sms_delivery` option (5.3) |
| **Webhook payload formats** per client (`generic`, `bicom`, `telnyx`) | `router.go:829-960` | Already covered: `BodyFormat`/`template` on Connector (integrations doc §3) |
| **Ops event stream and diagnosis** of message flow | `ops.go`, `diagnose.go` | Delivery log UI (integrations doc §4.5) |

**Don't copy:**

- Webhook auth = Basic with the *client's own gateway password* (`router.go:995-1010`), with no HMAC.
- Three in-memory retries driven by `time.Sleep`, with the `RetryCount == 666` sentinel (`msg_queue.go:34-63`, `router_records.go:110`).
- No 4xx/5xx distinction on webhook retries.
- `fetchMediaFromURL` (`web_server.go:2323`) fetches arbitrary URLs with no private-address guard. CallSign must use `utils/egress`.
- Media access by an unguessable token with a 7-day TTL (`media_storage.go`) is acceptable, but CallSign's design already chose HMAC-signed 24 h URLs. Keep those.

---

## 3. Gaps, by severity

**Security (fix in F0/M0):**
1. A tenant fax `gateway` endpoint can name any FreeSWITCH gateway, and the endpoint and caller ID name are interpolated into `originate` (`manager.go:526-540`). Gateways must come from the tenant's outbound routes (4.3), and every dialstring value must be escaped or validated.
2. Messaging inbound verification fails open (`webhook_handlers.go:64`), and status is never verified (`:95`).
3. Fax webhooks are unsigned. Box `NotifyWebhook` isn't checked with `egress.CheckURL` on save.

**Correctness:**

4. No inbound fax at all.
5. Outbound: the file is never saved and never converted, and storage isn't visible to FreeSWITCH.
6. Outbound results are invented: `bgapi` counts as success, and the status then flips to failed.
7. Fax retries and policy state are lost on restart.
8. Global endpoints are the only route for outbound faxes.
9. The messaging queue double-sends when there are several replicas, and items get stuck in `processing`.
10. Messaging statuses aren't monotonic, and early reports are dropped.
11. Inbound SMS isn't idempotent.
12. No E.164 normalisation on SMS inbound.

**Product parity (FusionPBX):**

13. Fax to email with a PDF, email to fax, a fax queue with retry status, fax detection on voice numbers, per-extension fax (ATA) handling, cover pages.
14. Tenant webhooks and events for messages and faxes.
15. Opt-out and limits.

**Ops:**

16. The API image has no ghostscript or libtiff tools, and no ffmpeg (which MMS transcoding in `services/messaging/transcode.go` also needs).
17. No retention purge for faxes.

---

## 4. Fax design

### 4.1 Storage and files

- Root: `/var/lib/freeswitch/storage/fax/<tenant_uuid>/<box_uuid>/{inbox,outbox}/<job_uuid>.{tif,pdf}`. This path is the volume shared by both containers. Make the root configurable (`FAX_STORAGE_DIR`); `TempDir` goes away.
- Each job keeps its **TIFF** (what was sent or received) and its **PDF** (for people). Received TIFFs are converted with `tiff2pdf` (libtiff-tools) or `magick`. The API image needs `ghostscript`, `libtiff-tools` and `imagemagick`; LibreOffice is optional, for F3.
- Downloads are served by the API with tenant checks (as today). For events and email, a signed link expiring in 24 h (integrations doc §11).

### 4.2 Data model changes

```go
// FaxBox (add)
InboundMode      string         // "receive" (rxfax into box) | "ring_extension" (bridge to Extension's devices, gateway mode)
Extension        string         // exists; used by ring_extension and as the box's internal number
DeliverEmail     pq.StringArray // replaces NotifyEmails semantics: PDF attached
EmailMode        string         // "full" (PDF) | "report" (summary + 1st-page thumbnail) | "failures_only"
NotifyWebhook    -> removed; tenants subscribe to fax.* events through Connectors (integrations doc)
EmailToFax       bool           // F3
EmailToFaxSenders pq.StringArray // allowed From addresses / domains (F3)
StationID        string         // fax_ident (TSI); defaults to the DID
DefaultCoverPage bool           // F3

// FaxEndpoint: keep box/tenant/global × {email, webhook, gateway}. Changes:
//   gateway endpoints: tenant scope may only name gateways the tenant's outbound routes can use;
//   global scope (system admin) unchanged. Webhook endpoints → ConnectorID *uint (integrations doc).
// New endpoint type "extension": bridge received fax calls to an extension (ATA) in gateway mode.

// FaxJob (keep) + add:
DocumentPath  string   // original upload (pdf/doc/png) kept for re-conversion and resend
ClaimedBy     string   // worker id; ClaimedUntil *time.Time — lease
Priority      int
CoverFields   datatypes.JSON // F3

// New: one row per attempt or delivery leg (mirrors gofaxserver fax_job_results.result_type)
type FaxAttempt struct {
    ID, FaxJobID, TenantID
    Kind        string    // reception | transmission | bridge | delivery_email | delivery_webhook | delivery_inbox
    Attempt     int
    CallUUID    *uuid.UUID
    Gateway     string
    UsedT38     bool; ECM bool; V17Disabled bool; PolicyRuleIDs pq.Int64Array
    Pages, TransferredPages, TransferRate int
    HangupCause, ResultText string; ResultCode int; T38Status string
    Negotiations int; BadRows int
    Outcome     string    // success | failure | partial
    StartedAt, EndedAt time.Time
}

// New: policy engine (port of gofaxserver faxpolicy.go; system-wide, optionally tenant-scoped)
type FaxPolicyRule struct { ID; TenantID *uint; Scope string /*dst|src|pair*/; Src, Dst string
    Effect string /*t38_off|t38_on|ecm_off|ecm_on|v17_off|softmodem_only*/; AppliesTo string /*both|softmodem|bridge*/
    Origin string /*manual|auto*/; FailureCount int; ExpiresAt *time.Time; Enabled bool; Note string }
type FaxPairState struct { Src, Dst, CallType string; LastUsedT38 bool; UpdatedAt time.Time }
```

`FaxNotificationLog` becomes the `delivery_*` rows of `FaxAttempt`. Drop it once that's migrated.

### 4.3 Outbound fax (UI, API, later email)

1. **Submit:** `POST /api/fax/send` (multipart):
   - fields `fax_box_id`, `to` (one number or a list), optional `cover` and `header`, and one or more `file` uploads;
   - the server checks the box belongs to the tenant, `to` against the tenant's dial rules, file type and size (default 20 MB) and the page cap;
   - it stores the original, converts to TIFF G3 (gs as above, with an output check and an exec timeout), counts pages, creates `FaxJob{status: queued}` and returns `202 {id, uuid, pages}`.

   The UI field names change to match the server. Add `POST /api/fax/jobs/:id/cancel`, which the UI already calls.
2. **Worker** (durable; replaces the goroutine sleep):
   - It claims a job with `UPDATE fax_jobs SET claimed_by=?, claimed_until=now()+'10 min' WHERE id = (SELECT id FROM fax_jobs WHERE status IN ('queued','retry') AND (next_retry_at IS NULL OR next_retry_at<=now()) AND (claimed_until IS NULL OR claimed_until<now()) ORDER BY priority, created_at FOR UPDATE SKIP LOCKED LIMIT 1) RETURNING *`.
   - Concurrency is capped globally (`FAX_MAX_CHANNELS`) and per tenant.
3. **Gateway choice:**
   - Resolve through the tenant's **outbound routes** for `to`, the same code voice uses, giving a gateway list in order. Global fax gateway endpoints (a system "fax carrier") come first when a system admin sets them.
   - A tenant can't name an arbitrary gateway.
4. **Send:**
   - Use a dedicated ESL connection: `api originate {origination_uuid=<call_uuid>,origination_caller_id_number=<box DID>,fax_ident=…,fax_header=…,fax_use_ecm=…,fax_disable_v17=…,fax_enable_t38=…,fax_enable_t38_request=…,ignore_early_media=true,fax_verbose=…,<rtp vars>}sofia/gateway/<gw>/<to> &txfax(<path>)`.
   - Filter events on the call UUID and wait for `spandsp::txfaxresult` and `CHANNEL_HANGUP_COMPLETE` (as in `freeswitch_outbound.go`).
   - Every value goes through an escaper that rejects `{}`, `,`, `'`, whitespace and `^^` in variable values, plus a `[A-Za-z0-9_.-]` check on gateway names.
5. **Result → attempt row:**
   - Success: `complete`.
   - Retriable failure (busy, no answer, T.38 negotiation, bad rows, a 5xx-like cause): `retry`, with `next_retry_at = now + backoff(attempt)` (1 m, 5 m, 15 m, with jitter; up to `MaxRetries`, default 3). Then try the next gateway in the list.
   - Permanent failure (`UNALLOCATED_NUMBER`, `INVALID_NUMBER_FORMAT`, a policy refusal): `failed`.
   - Retry-chain escalation and learning: `escalateRetryChain` and `LearnFaxPolicyFailure` from gofaxserver.
6. **Notify** the sender: email per box `EmailMode`, the `fax.sent` / `fax.failed` events and a WebSocket update.

### 4.4 Inbound fax and T.38 ⇄ G.711 bridging

**Dialplan entry.** Add `DestFaxBox` to `models/destination_registry.go` (module `ModuleFax`, target `entity` = box extension). Its action is `set callsign_app=fax` plus `socket` (`route.SocketActions`). Inbound numbers, IVR options, time conditions and the rest can then all point at a fax box through the shared picker.

**Fax ESL module** — `services/esl/modules/fax/`. It plays the role of `freeswitch_inbound.go`, with CallSign's dispatcher in place of gofaxserver's listener.

1. Read the domain, DID, caller and box. Resolve the policy (`softmodem` or `bridge` call type).
2. Apply the RTP media variables to the a-leg.
3. By the box's `InboundMode`:
   - **`receive`:**
     - set `fax_enable_t38`, `fax_enable_t38_request` and `fax_ident`;
     - `answer`, then `rxfax <inbox path>`;
     - collect `spandsp::rxfaxnegociateresult`, `rxfaxpageresult` and `rxfaxresult`;
     - on hangup, write a `FaxJob{direction: inbound}` and a `reception` attempt, then enqueue delivery.
     - A zero-page failure is notify-only. A partial reception is delivered and marked failed.
   - **`ring_extension`** (fax machine on an ATA, carrier → device):
     - set `fax_enable_t38=<policy>` and `fax_enable_t38_request=<policy>` on the a-leg (the carrier side);
     - set `sip_execute_on_image=t38_gateway self nocng`;
     - bridge to the extension's registered contacts with a b-leg prefix of `{absolute_codec_string=PCMU,PCMA,<rtp vars>,fax_enable_t38=<device.T38Enabled>}`. Plain G.711 is the default toward the ATA; if the ATA supports T.38 and the carrier does too, use passthrough (`t38_passthru=true`) instead of gateway mode;
     - record a `bridge` attempt (no file). A bridge that fails during SIP negotiation teaches a `bridge`-scoped `t38_off` rule (`LearnFaxPolicyBridgeFailure`).

**Device → carrier** (an ATA fax machine dialling out, G.711 → T.38):
- Extensions and devices get a `FaxLine bool` (a device-line setting; the existing `Device.T38Enabled` becomes meaningful).
- When the calling device line is a fax line, the outbound route's XML adds these to the b-leg export:
  - `fax_enable_t38=true`, `fax_enable_t38_request=<policy for dst>`;
  - `sip_execute_on_image='t38_gateway self nocng'`;
  - the RTP variables;
  - VAD and comfort noise off.

  This is the mirror image of gofaxserver's "upstream" bridge (`freeswitch_inbound.go:390-415`).
- If the carrier refuses T.38, the call stays G.711 end to end with jitter-buffer hardening. The policy engine learns `t38_off` for that destination.
- This runs in the generated dialplan, not the ESL module, so ordinary outbound routing is unchanged.

**Fax detection on voice numbers (F3):**
- Per inbound number: `fax_detect = off | to_box:<id>`.
- It runs `spandsp_start_fax_detect transfer '<box ext> XML <domain>' 3`; FusionPBX offers the same per destination.

### 4.5 Delivery of received faxes

The worker claims `delivery_*` work per job and uses gofaxserver's semantics:
- endpoint types run in parallel; within a type, priority tiers fail over;
- box endpoints shadow tenant endpoints.

| Channel | Behaviour |
|---|---|
| Inbox | Always: the job row *is* the inbox. Idempotent on job UUID. |
| Email | Tenant SMTP (existing `sendFaxEmail`). PDF attached (`full`), or a summary with a first-page thumbnail (`report`). **Single attempt** (see 2.1); a failure is recorded and the ladder moves on. |
| Webhook | `FaxEndpoint.ConnectorID` → the integrations Connector (signed, egress-guarded). Body: the `fax.received` event; the document as a signed URL by default, inline base64 optional (the `webhook_form` equivalent). Retries follow the outbox policy. |
| Extension | `ring_extension` mode covers the live case. For store-and-forward to an ATA, a `gateway`-type endpoint whose target is an extension runs `txfax` toward the device, G.711 only. |

### 4.6 Status and events

- `FaxJob.status`: `queued → converting → sending|receiving → retry → complete|failed|cancelled`. The phase and the "attempt n/m via gw X, waiting until T" detail come from the latest `FaxAttempt` and `next_retry_at`.
- WebSocket `EventFax` on every change, through the existing hub, so the inbox, outbox and active views update live.
- **Δ** Add to the integrations doc's event catalogue (§4.3):
  - `fax.received` (`job_id`, `box`, `from`, `to`, `pages`, `document_url`, `success`);
  - `fax.sent` and `fax.failed` (`job_id`, `attempts`, `result_text`, `hangup_cause`);
  - `fax.status`.

### 4.7 API sketch

```
POST   /api/fax/send                      multipart: fax_box_id, to[], file[], header?, cover{}?   → 202 {job}
GET    /api/fax/jobs?direction=&box_id=&status=&q=&page=
GET    /api/fax/jobs/:id                  job + attempts[] + page_results[]
GET    /api/fax/jobs/:id/download?format=pdf|tiff|original
POST   /api/fax/jobs/:id/retry            only failed/cancelled; reuses stored TIFF
POST   /api/fax/jobs/:id/cancel           queued/retry → cancelled; sending → uuid_kill
POST   /api/fax/jobs/:id/forward          {to[]} re-send a received fax
GET    /api/fax/active                    in-flight with attempt detail
GET/POST/PUT/DELETE /api/fax/boxes, /api/fax/endpoints   (endpoint validation per 4.2)
# system admin
GET/POST/PUT/DELETE /api/system/fax/policies      (+ POST /:id/expire, GET /resolve?src=&dst=&type=)
GET    /api/system/fax/pair-states
# public v1 (after API keys, integrations step 2): POST /v1/faxes, GET /v1/faxes/:id — scope faxes:send/read
```

---

## 5. Messaging design (adds to `MESSAGING_CONNECTORS_DESIGN.md`)

### 5.1 Routing model

This doc keeps the connectors doc's model: connector per number → tenant default → system default, and inbound on a per-connector URL. Additions:

- **Single source of truth:** routing reads `Destination` (`sms_enabled`, `sms_mode`, `sms_connector_id`, `sms_delivery`). `MessagingNumber` stays the *system inventory* that a system admin assigns to tenants. On assignment it creates or updates the tenant's `Destination` SMS fields, and routing never reads it.
- **Normalise to E.164** on every inbound and outbound number, using the voice helper (connectors doc step 1).
- **Tenant check on inbound** (connectors doc §2.1). A tenant connector only accepts that tenant's numbers; anything else gets `404`, is logged and is not stored.

### 5.2 Message records and statuses

Use `Message` and `ChatMessage` (exist) plus the queue item. Add:

```go
// on the outbound record (Message/ChatMessage via the queue item)
ConnectorID   uint
ExternalID    string  // index (connector_id, external_id) UNIQUE where not empty
Status        string  // queued → sending → sent → delivered | failed | undeliverable  (+ read)
StatusReason  string
StatusAt      time.Time
Attempts      int
// new: audit trail, one row per change (gomsggw msg_records idea, normalised)
type MessageEvent struct { ID; MessageID; TenantID; Kind string /*accepted|attempt|status|webhook*/
    Status string; Detail string; ConnectorID uint; At time.Time }
// inbound idempotency
UNIQUE (connector_id, external_id) on inbound messages
```

**Monotonic status:**

- Rank `queued 0 < sending 1 < sent 2 < delivered|failed|undeliverable 3 < read 4`. Apply an update only when its rank is higher than the current one, so a late `sent` never replaces `delivered`, while a late `failed` after `sent` (carriers report failures late) still applies.
- Once a message is terminal (rank 3), only `read` may follow `delivered`.
- Every received report is stored in `MessageEvent`, whether or not it is applied.

### 5.3 Where inbound goes (Δ to connectors doc §2.2)

`sms_delivery` keeps `inbox | webhook | both` and **adds `email`**, which can combine with the others: the gomsggw per-number email delivery, using tenant SMTP, with MMS as attachments up to a size cap and links beyond it. Tenant webhooks stay event subscriptions. A subscription `Filter` gains `numbers: []` so different numbers can go to different apps; this is gomsggw's per-number webhook, expressed in the integrations model.

### 5.4 Inbound and status webhooks (carrier → CallSign)

- **Fail closed:**
  - A connector that has no inbound secret (or, for Telnyx, no public key) rejects inbound with `503 connector_not_configured`.
  - Status webhooks are verified exactly like inbound.
  - Timestamps older than 5 minutes are rejected.
- **Idempotent:** an insert that conflicts on `(connector_id, external_id)` returns `200` with the existing id.
- **Early status:**
  - A report whose `external_id` isn't known yet goes into `message_status_pending` (`connector_id`, `external_id`, `payload`, `received_at`).
  - When the queue writes `external_id` after a send, it applies any pending rows in the same transaction.
  - A sweeper drops rows after 1 h.

  This is the database version of gomsggw's 0/2/5/15 s retry (`carrier_status.go:13`) and survives restarts.
- **Adapter interface** gains `MapStatus(raw) (status, reason)` (as in `telnyxFinalStatus` / `twilioFinalStatus`) and `StatusCallbackURL(connector)`, which sets the per-message callback where the carrier supports it.

### 5.5 Outbound queue (CallSign → carrier)

- **Claim with a lease:** `… FOR UPDATE SKIP LOCKED`, `claimed_until = now()+2m`. Items stuck in `processing` past their lease return to `retry`.
- **Per-conversation ordering**, from gomsggw `convo.go`:
  - an item is claimable only if no earlier item for the same `(connector_id, from, to)` is `pending | processing | retry`;
  - implemented as a `NOT EXISTS` subquery on an index over `(connector_id, from_number, to_number, created_at)`;
  - a failed head doesn't block the conversation forever: once it is terminal, the next item moves.
- **Classify:**
  - `2xx` → `sent`;
  - `4xx` (except 408 and 429) → `failed`, with the carrier's error;
  - `408`, `429`, `5xx` and network errors → `retry`, with backoff 30 s, 2 m, 10 m, 30 m and jitter, honouring `Retry-After`; give up after `max_attempts` or 1 h;
  - `opted_out`, `no_connector` and `limit_exceeded` are failed before any send (`rejected`, as in gomsggw `MsgStatusRejected`).
- **Media:** attachments stored locally get signed 24 h URLs (connectors doc §3.1). Remove the `ExternalURL`-only limitation.

### 5.6 Tenant webhook delivery (CallSign → tenant systems)

This doc uses the integrations doc's design as written: Connector + `event_outbox` + `event_deliveries`, `CallSign-Signature: t=,v1=` HMAC-SHA256, two secrets valid during rotation, `utils/egress` on save and on send, and a 64 KB response cap. Details it adds or makes explicit:

- **Dead letters:**
  - A delivery that exhausts its retries (24 h) becomes `dead`, not deleted. It stays 14 days, alongside successful deliveries.
  - UI: filter by `dead`, **Redeliver** one or all, which re-sends with the same event `id` so receivers dedupe.
  - The subscription auto-disables after N consecutive dead deliveries (integrations §4.1).
- **Ordering:**
  - per subscription, `message.*` events for the same message are delivered in `sequence` order: a delivery waits while an earlier one for the same `(subscription, message_id)` is still pending;
  - other events stay best-effort ordered (integrations §4.5).
- **Headers:**
  - `CallSign-Event-Id` and `CallSign-Event-Type`;
  - `CallSign-Delivery-Attempt`;
  - `Idempotency-Key` = event id.
- **Payload:** the connectors doc's Message v1 as `data`. No password-in-Basic-auth fallback (the gomsggw pattern); bearer, basic and header auth come from the Connector's own secret fields.

### 5.7 API sketch

The connectors doc §3.5 has the API: `POST /v1/messages`, `GET /v1/messages`, `/messaging/inbound|status/{connector_uuid}`. Add:

```
GET  /api/messaging/messages/:id/events          audit trail (MessageEvent)
GET  /api/integrations/deliveries?status=dead&subscription_id=
POST /api/integrations/deliveries/:id/redeliver   (and POST …/redeliver-all?subscription_id=&status=dead)
GET  /api/system/messaging/connectors/:id/log     last 100 inbound/status/outbound requests (bodies redacted)
```

---

## 6. Licences and code reuse

| Repo | Licence | Notes |
|---|---|---|
| sagostin/gofaxserver | **GPL-2.0-only** (`LICENSE`; headers say "version 2 of the License", with no "or later") | A fork lineage of gonicus/gofaxip, with outside contributors (`AUTHORS`: gonicus and others). Your own copyright covers only your changes. |
| sagostin/gomsggw | **GPL-3.0** (`LICENSE.md`) | Contributors: you plus an automation account (`openhands-agent`). In practice you can relicense your own code. |
| CallSign | `LICENSE.md` = GPL-2.0 text, but `README.md:5,130` says **MIT** | Already contains GPL-2.0 code: `api/services/fax/gofaxlib/*` ("Originally from GOfax.IP"), plus ports of `manager.go` and `services/security/*` from gofaxserver. |

**What this means:**

1. **Fix the README/LICENSE mismatch first.** With gofaxip code inside, CallSign can't honestly be MIT unless that code is removed and rewritten. The simplest consistent choice is GPL-2.0-or-later, or GPL-2.0-only to match gofaxip.
2. **Code from gofaxserver** (the policy engine, txfax tracking, tiff conversion) can be copied if CallSign is GPL-2.0. Keep file headers and attribution ("Ported from gofaxserver, © Shaun Agostinho; GPL-2.0"). Parts written only by you can be relicensed by you; parts that came from gofaxip can't.
3. **Code from gomsggw:** GPL-3.0 can't go into a GPL-2.0-only work. Either:
   - relicense the specific pieces as the sole copyright holder (check that the `openhands-agent` commits in those files are yours to relicense), or
   - port the **patterns** only.

   Everything in section 5 is written so that pattern-only porting works.
4. Don't copy vendored dependencies or the gofaxserver portal UI.

---

## 7. Phased plan

Each step ships on its own with tests.

**Fax**

- **F0 — honest basics (S):**
  - multipart upload, saved and converted with gs plus the output check;
  - storage under `/var/lib/freeswitch/storage/fax`;
  - txfax with real event tracking (no `bgapi`);
  - dialstring escaping;
  - tenant gateway endpoints limited to the tenant's routes;
  - the cancel route;
  - UI compose fields fixed;
  - ghostscript, libtiff-tools and imagemagick (and ffmpeg) added to `api/Dockerfile`.
- **F1 — inbound and a durable queue (M):**
  - the `DestFaxBox` destination type;
  - the ESL `fax` module (`receive` mode);
  - `FaxAttempt`;
  - a DB-claimed worker for send and delivery;
  - email (PDF or report) and inbox delivery;
  - box notification TODOs removed;
  - WebSocket status;
  - an endpoints UI in `FaxBoxForm.vue`.
- **F2 — devices and policy (M/L):**
  - `ring_extension` gateway mode;
  - `FaxLine` on device lines, with the outbound T.38 gateway export;
  - port `fax_policy_rules` and `fax_pair_states` with learning, retiring `RetryStrategy`;
  - `fax.*` events through Connectors (after integrations step 3);
  - the policy admin UI.
- **F3 — parity extras (M):**
  - email-to-fax (IMAP poll per box, sender allowlist);
  - cover pages and Office/image conversion;
  - CNG detection on inbound numbers;
  - retention purge;
  - forwarding;
  - drain before restart;
  - public `/v1/faxes`.

**Messaging**

- **M0 — hardening (S):** ✅ done (2026-12-23).
  - fail-closed and verified status webhooks;
  - inbound idempotency;
  - queue lease plus `SKIP LOCKED`;
  - 4xx/5xx classification;
  - monotonic status;
  - `message_status_pending`;
  - E.164 normalisation.

  > **Notes**
  > - **Webhooks:** Telnyx webhooks (inbound and status) are checked with Ed25519 over `timestamp|body`, using the account's public key in `TELNYX_PUBLIC_KEY` (the old `TELNYX_WEBHOOK_SECRET` name still works). Timestamps more than 5 minutes off are refused, so captured webhooks can't be replayed. The old check was HMAC, which Telnyx doesn't use, so it could never have passed. With no key every webhook is refused; `MESSAGING_INSECURE_WEBHOOKS=true` skips the check, for development only. A finalized message now takes its outcome from the recipient's status (delivered, failed, or sent when the carrier never confirmed) instead of always counting as delivered.
  > - **Inbound:** each carrier message is stored once (`inbound_receipts`, unique on provider and message ID); a retried webhook gets 200 and changes nothing. If storing fails the receipt is dropped, so the carrier's retry still works. A message for a number that isn't ours is answered 200 and logged, so it isn't retried forever. The sender is stored as E.164 in the tenant's country, and the number messaged matches however the DID was stored (`+1…`, `1…` or 10 digits).
  > - **Queue:** items are claimed with a lease (`claimed_until`) by a conditional update, as the fax worker does, rather than `SKIP LOCKED`, so it also works on sqlite. A send whose worker died is taken again once its lease runs out, or failed if it was on its last attempt. Carrier 4xx answers (except 408 and 429) fail at once; 5xx, 408, 429 and network errors are retried at 30 s, 2 m and 10 m.
  > - **Status:** statuses only move forward (pending → processing → sent → delivered/failed); a late or repeated report never moves a message back. A report that arrives before the send has recorded the carrier's ID is held in `message_status_pendings` for an hour and applied when it is.
  > - **Fixed on the way:**
  >   - Message text was never readable. The body is stored encrypted, but inbound SMS to a dedicated number never set it, and nothing decrypted it on read. The `Message` and `ChatMessage` models now encrypt on save and decrypt on load (`enc:` marked; older unmarked rows still decrypt), so every path gets the same treatment.
  >   - The portal's send took the provider from the request and queued without linking the message, so its status never changed. The Messaging page's replies sent only a conversation and the text, so they were queued with no numbers at all. A reply in a conversation now uses the conversation's numbers; other sends must come from one of the tenant's SMS numbers. Either way the provider comes from the number and the recipient is converted to E.164.
  >   - A provider's Base URL is now used, which makes carrier mocks and test accounts possible.
  > - **Tested live** against a carrier stub: unsigned, badly signed and 10-minute-old webhooks were refused (401). A signed inbound was stored once, encrypted, with a formatted sender normalised; the repeat was answered "duplicate". Sends from the portal reached the stub with their text. A 400 failed the message at once with the carrier's reason; a 503 was scheduled for retry; a send from another tenant's number was refused. A "delivered" report marked the message delivered, a later "sent" didn't undo it, and a report for an unknown message ID was held.
- **M1 — connectors doc steps 1–2:** ✅ done (2026-12-23).
  - adapter registry built from DB credentials;
  - per-connector URLs (keep the old Telnyx alias);
  - connector resolved from the `from` number;
  - `MessagingNumber` → `Destination` sync;
  - `MessageEvent`.

  > **Notes**
  > - **Connectors from their own credentials:** adapters come from a registry (`messaging.RegisterAdapter`) and are built from each connector's row: its API key (stored encrypted, `enc:`), messaging profile and API address. They reload whenever a system admin changes a connector. A system Telnyx connector with no key of its own still uses `TELNYX_*`, so older installs keep working. Connector types the server can't use are listed as "needs setup" instead of being silently skipped.
  > - **Webhook URLs:** each connector has `POST /api/webhooks/messaging/{uuid}/inbound` and `/status`, checked with that connector's own key (its public key for Telnyx). This is not the design's `/api/v1/...` path, because that group requires an API key. A connector with no key answers `503 connector_not_configured`, and an unknown one `404`. The old `/api/webhooks/telnyx/*` URLs go to the first system Telnyx connector, which counts as the same connector, so a message the carrier sends to both is stored once. Delivery reports are matched within their connector, since carrier message IDs are only unique per carrier.
  > - **Which connector sends:** the number's own connector, then the tenant's own connector, then the system default (the enabled system connector with the lowest priority; "Make default" puts one first). Sends with no usable connector are refused with a clear error rather than queued. A number whose connector is off is refused too, not moved to another carrier that wouldn't own it.
  > - **Tenant check:** a tenant connector only accepts that tenant's numbers; anything else gets `404` and isn't stored. Tenant admins can only point a number at a system connector or their own; before this they could pick any connector ID, including another tenant's.
  > - **Numbers:** `MessagingNumber` is the system inventory. Numbers are normalised to E.164 on save. Giving one to a tenant sets SMS on that tenant's DID (any stored form), or creates an SMS-only DID that doesn't take calls. Moving or deleting it turns SMS off again on the old tenant's DID. A number another tenant has as a DID can't be given out. Routing reads only the DID.
  > - **`MessageEvent`:** one row per step: queued, each send attempt (with the carrier's ID or error), every delivery report (marked when it didn't apply, with why), and inbound arrival. Kept 90 days. `GET /api/messaging/messages/:id/events`.
  > - **UI:** System → Messaging replaces the old provider page. Most of that page was a mock-up: the secret it asked for was never sent, the webhook URL it showed was made up, and transforms lived only in the browser. Connectors show their webhook URLs with copy buttons, whether they're ready (and what's missing), and the default. Numbers can be given to a tenant.
  > - **Tested live:** a connector was added through the page (a bad public key was refused) and stored with an encrypted key. A number given to tenant 1 created an SMS-only DID, and one another tenant had was refused. A signed inbound on the connector's URL was stored; the same message on the old URL counted as a duplicate; an unsigned one got 401 and an unknown connector 404. A portal send reached the stand-in carrier with the connector's own key, profile and address, and its history showed queued → sent → delivered. With the connector off, sends were refused. Deleting the connector was blocked while a number used it, and deleting the number turned SMS off on the DID.
- **M2 — tenant delivery:** split in two.
  - **M2a** ✅ done (2026-12-23): `message.*` through the integrations outbox, with dead letters, redeliver and per-message ordering; the subscription `numbers` filter.
  - **M2b** ✅ done (2026-12-23): per-conversation outbound ordering; `sms_delivery` including `email`.

  > **M2a notes**
  > - **Shared event system** (integrations step 3, built here as the dependencies note allows): `Connector` (URL, sign-in, signing secret, timeout), `EventSubscription` (event types or `message.*`, an optional path, a `numbers` filter), `EventOutbox` and `EventDelivery`, in `services/events`. Code raises an event with `events.Publish`, which writes nothing when no enabled subscription takes it, so tenants without integrations pay nothing.
  > - **Delivery:** a worker fans each outbox row out to matching subscriptions (once, even with several replicas) and posts the envelope `{id, type, version, occurred_at, tenant, sequence, data}`. Each post is signed (`CallSign-Signature`, as fax webhooks), carries `CallSign-Event-Id`, `CallSign-Event-Type`, `CallSign-Delivery-Attempt` and `Idempotency-Key`, goes through the egress guard, follows no redirects and reads at most 64 KB of the answer. 2xx is delivered; 408, 429, 5xx and network errors are retried at 10 s, 1 m, 5 m, 30 m, 2 h and 6 h (±20%), until 24 h after the event; other 4xx are dead at once. A 410 turns the subscription off, as do 10 dead deliveries in a row; the reason is shown, and turning it back on clears the count. Delivered and dead rows are kept 14 days.
  > - **Ordering:** events about one message share an order key and are numbered (`sequence`). A subscription gets them in order: a later event waits while an earlier one is retried.
  > - **Redeliver:** one delivery, or every dead one of a subscription, is queued again with the same event ID.
  > - **Secrets:** the signing secret is shown once; a new one can be made, and the old one keeps signing alongside it for 24 hours. The sign-in secret (bearer token, password or header value) is stored encrypted and never returned.
  > - **Message events:** `message.received` (inbound stored), `message.sent` (carrier accepted it) and `message.status` (delivered or failed, including a refused or abandoned send). `data` is the Messaging format v1 message (§3.1 of the connectors doc) with the segment count and encoding estimated, and the conversation, thread or extension in `context`. Media is a count for now. Numbers are compared as E.164.
  > - **UI:** Tenant Settings → Integrations: connectors with a test send that shows the request, headers (secrets masked) and answer; subscriptions with event and number choices and their health; a delivery log filtered by subscription and status, with the event and the receiver's answer, and "Send again".
  > **M2b notes**
  > - **Where texts go:** each number's `sms_delivery` is `inbox` (CallSign keeps the conversation; integrations still get `message.received`) or `webhook` (only the integrations get it; nothing is stored). `both` is read as `inbox`, since inbox already raises events. A number set to integrations only whose integrations would take nothing (none subscribed, or all turned off) keeps the text in the inbox and logs why, so texts are never dropped.
  > - **Email:** `sms_email_to` (up to 5 addresses) emails every inbound text, whatever the delivery mode, through the tenant's mail server (the same choice of server as fax and voicemail), in the background so the carrier's webhook is answered at once. Media is fetched through the egress guard and attached up to 5 MB a file and 10 MB an email; anything larger or unreachable is listed as a link. The wording is a new "Text message received" email template. Each address is tried once, and the outcome goes in the message's history (`email` events) when CallSign stored the message.
  > - **Send order:** a queued text can be claimed only when no earlier text in the same conversation (connector, from, to) is waiting, retrying or being sent, so a retry never lets a later message overtake it. A text that fails for good lets the next one go. Other conversations aren't held up. The rule is a `NOT EXISTS` on a new `(provider_id, from_number, to_number)` index, and works with several API replicas.
  > - **UI:** the tenant's Messaging Numbers page was a mock-up: it read fields the API doesn't return and its settings (voice handler, reply flags, webhook URL) were never saved. It now lists the tenant's texting numbers and sets the inbox (shared, or one extension's, with the extension chosen there), where arriving texts go, and the email addresses. It warns when "integrations only" has no integration to go to.
  > - **Tested live** with a stand-in carrier, receiver, media host and mail server: with no integration, a picture text to an integrations-only number stayed in the inbox and was emailed to both addresses with the picture attached, recorded in its history; with a subscription, a text went to the integration only (nothing stored) and was still emailed; with the carrier busy for one guest, that guest's second text waited for the first one's retry while another guest's text went straight through.
  > - **Tested live (M2a)** against a stand-in receiver and carrier: a loopback URL was refused; the test send arrived signed with the bearer token; an inbound text, a reply and its delivery report raised `message.received`, `message.sent` and `message.status` in order at the subscription's path; a 400 was dead at once and went through when sent again with the same event ID; a 503 went through on its second try; a 410 turned the subscription off and nothing more was queued for it.
- **M3 — compliance and adapters:**
  - ✅ opt-out and HELP, with auto-reply cooldown (M3a, 2026-12-23);
  - ✅ plan usage limits (minute, day, month) (M3a);
  - ✅ the `callsign_http` adapter (M3b, 2026-12-23), then ✅ `twilio_compat` (M3c, 2026-12-23);
  - ✅ the connector request log UI (M3b).

  > **M3b notes**
  > - **HTTP connector:** a system connector of type "CallSign HTTP (any gateway)" sends each text as JSON in the CallSign format (connectors doc §3) to the URL set on it, signed with `CallSign-Signature` and with an optional bearer token. A 2xx with `external_id` accepts it; 4xx fails it for good with the gateway's `error.code: message`; 408, 429, 5xx, timeouts and a 2xx without `external_id` are retried. Sends go through the egress guard, so private addresses need `EGRESS_ALLOWED_CIDRS`. The gateway posts inbound texts and delivery reports to the connector's two URLs, signed with the same secret or with it as a bearer token. A gateway that sends the wrong shape gets a 400 that says what's wrong. The connectors doc §3.6 lists what differs from the design (no inline or signed media yet, one number in `to`).
  > - **Signing secret:** made when the connector is added and shown once; it can be replaced from the edit form.
  > - **Request log:** every connector, Telnyx too, keeps its last 100 sends, inbound texts and delivery reports: time, numbers, external ID, HTTP status, outcome and duration, never the text. System → Messaging → *Requests*, filtered by kind.
  > - **Tested live** with a stand-in gateway that checks CallSign's signature: an unsigned inbound text was refused (401) and a signed one stored once (its retry answered "duplicate"); one without `external_id` got a 400 naming it; a reply from the shared inbox reached the gateway signed, with the bearer token and tenant, and was sent; a send the gateway refused (400 `invalid_number`) failed at once with that reason; a signed `read` report marked the reply delivered in the queue and the inbox; an unknown status got a 400; all ten requests showed in the connector's log. The connector page itself wasn't checked in a browser (the test browser was signed out).

  > **M3c notes**
  > - **Twilio-compatible connector** ("Twilio-compatible" in the carrier picker): account SID and auth token, and an optional API address for other carriers with a compatible API (the address up to `/2010-04-01`). Sends are a form POST to `…/2010-04-01/Accounts/{SID}/Messages.json` with basic auth, the text, each picture as `MediaUrl`, and `StatusCallback` when `PUBLIC_URL` is set. The carrier's `code: message` is kept on a refusal; 4xx fails for good (401 too: wrong credentials), 429 and 5xx are retried. The carrier's own address goes out directly; a custom address goes through the egress guard.
  > - **Webhooks** are checked with `X-Twilio-Signature` (HMAC-SHA1 of the URL the carrier called plus the sorted form fields, keyed with the auth token; the code matches the carrier's documented example). The URL is `PUBLIC_URL` plus the path, or, without it, the forwarded scheme and host; set `PUBLIC_URL` to the address the carrier calls. Inbound texts are answered with an empty TwiML `<Response/>` (adapters can now give their own answer). Status `sending`/`sent` → sent, `delivered`/`read` → delivered, `undelivered` → undeliverable, `failed`/`canceled` → failed; others (such as `receiving`) are logged and ignored.
  > - **Not built:** sending through a messaging service SID instead of a number, and API-key (SK…) credentials instead of the auth token.
  > - **Tested live** with a stand-in carrier: a webhook signed with the wrong token was refused; a signed inbound text was stored once (its retry answered with the same empty TwiML); an inbox reply went out form-encoded with basic auth and was sent; a send the carrier refused (21614, not a mobile number) failed at once with that reason; `sent` then `delivered` reports marked the reply delivered in the queue and the inbox, and `receiving` was ignored; all of it was in the connector's request log.

  > **M3a notes**
  > - **Keywords:** a text that is only a keyword (case, spaces and punctuation ignored, so "Stop." and "stop all" count but "please stop texting me" doesn't): STOP, STOPALL, UNSUBSCRIBE, CANCEL, END, QUIT, OPTOUT opt the person out of texts from that number; START, UNSTOP, OPTIN opt them back in; HELP, INFO get the help reply. The text still reaches the inbox or integrations as usual. Opt-outs are per (tenant, our number, their number), stored as E.164, and raise a `message.opt_out` event for integrations.
  > - **Refusals:** sends to someone who opted out are refused before anything is stored: 422 `opted_out` from the send API and from replies in the shared inbox. CallSign's own replies to STOP, START and HELP always go.
  > - **Replies:** on by default, with wording per tenant (Settings → Texting; `{name}` is the tenant's name; empty uses the default). The same reply goes from a number to a person at most once an hour, so two auto-responders can't loop. A connector marked "the carrier answers STOP, START and HELP itself" records opt-outs but sends no replies.
  > - **Plan limits:** `max_texts_minute`, `max_texts_day`, `max_texts_month` on the tenant profile (-1 unlimited, 0 none). Every queued send counts once, whatever its length; replies to keywords don't count. Days and months are in the tenant's time zone. Over a limit the send API answers 429 `limit_exceeded` ("Your plan allows 500 texts a day; try again later"). Settings → Texting shows this minute, today and this month against the plan.
  > - **Fixed on the way:** replies in the shared inbox were stored but never sent as texts; they're now queued like any other send (and refused with a reason when they can't go). Settings → Messaging API was a mock-up (a provider, account SID and token the API ignored, and a made-up webhook URL); it's replaced by Settings → Texting, since the carrier connector is set up by the provider.
  > - **Not done:** SMS and MMS aren't limited separately, and inbound texts aren't limited. Connector rate limits (`rate_limit_per_second`) are still unused.
  > - **Tested live** with a stand-in carrier: "Stop." opted the guest out and the confirmation went out; a send to them from the API and a reply from the shared inbox were refused with the reason; START opted them back in, and the inbox reply then went out; two HELP texts within a minute got one reply; with a plan of 8 texts a day the 9th send was refused while a HELP reply still went; a plan with 0 texts a month refused every send; the Texting page saved a custom HELP reply (sent with the tenant's name) and removed an opt-out.

Dependencies:
- F2 events and M2 need integrations step 3 (Connector, outbox). If it isn't built yet, build the Connector/outbox code in M2 and share it, as the connectors doc already allows.
- F0 and M0 have no dependencies.

---

## 8. Risks

| Risk | Mitigation |
|---|---|
| T.38 interop varies by carrier and ATA (re-INVITE glare, bad UDPTL redundancy, ATAs that claim T.38 and fail) | Policy engine with auto-learning and manual rules. G.711 to devices by default. Per-route variable overrides. Keep `fax_verbose` switchable per job. |
| G.711 fax over jittery or lossy paths | Jitter buffer and codec pinning on fax legs, no VAD or CNG, and ECM on by default. Document that G.711 fax across the public internet is best-effort. |
| Shared storage between the API and FreeSWITCH containers | One root under `/var/lib/freeswitch`. A startup check that both sides can see a test file (log loudly if not). |
| Duplicate faxes from retries (email after DATA, a txfax result lost on an ESL drop) | Email single-attempt. On ESL disconnect mid-call, look up the call UUID with `uuid_exists` and the CDR before retrying, and mark the attempt `unknown` rather than resending blindly. |
| Fax ports exhausting FreeSWITCH or carrier channels | Global and per-tenant concurrency caps. Fax channels count against the tenant's call limits. |
| Messaging double sends during the migration to leases | Deploy M0 before running more than one API replica. Idempotency on the `(connector, external_id)` side for inbound. |
| GPL obligations | Section 6. Resolve the licence before porting more code. |
| Policy rule growth (auto rules per remote number) | TTL on auto rules (gofaxserver default) and an index on `(scope, dst)`. Purge expired rules. |

---

## 9. Test strategy

**Unit (Go, no FreeSWITCH):**
- **Policy resolution table tests:** specificity, manual over auto, "off" over "on", expiry, learning thresholds, healing. gofaxserver's `faxpolicy_test.go` covers the cases and can be ported with the engine (GPL-2.0, section 6).
- **Dialstring builder:** escaping, injection attempts (`a,b}`, `'`, `^^:`), and rejection of gateway names.
- **Endpoint ladder:** parallel types, failover tiers, box shadowing tenant, notify-only and partial receptions (pattern: gofaxserver `queue_ladder_test.go`).
- **Conversion:** gs exiting 0 with empty output is rejected (use a stub binary on `PATH`), page counts, size and page caps.
- **SpanDSP event parsing:** the existing `gofaxlib/faxresult.go` with recorded event fixtures.
- **Messaging:**
  - the monotonic status matrix;
  - the early-status buffer;
  - inbound idempotency;
  - 4xx/5xx classification;
  - the per-conversation claim query (two conversations interleaved, a failed head);
  - signature verification (valid, stale, wrong secret, empty secret fails closed).
- **Webhook delivery:**
  - signing vector tests;
  - redirect and private-address refusals through `utils/egress`;
  - retry schedule and dead-lettering;
  - redeliver keeps the event id.

**Integration (Postgres in Docker, as the existing `_pg_test` patterns):**
- Two workers claiming concurrently: no double send, and lease expiry recovers.
- Migrations from `FaxNotificationLog` and `MessagingNumber`.

**ESL fakes:**
- `services/esl/dispatch_test.go` already dials as FreeSWITCH.
- Extend it to script the fax module: a connect reply with `callsign_app=fax`, then `rxfaxresult` events, then a hangup → expect a job and attempt rows.
- For txfax: a fake ESL server that answers `originate` and emits `txfaxresult`.

**Live (manual, documented checklist; needs the stack):**
- FreeSWITCH loopback: one profile `txfax` → a box DID → `rxfax`, with T.38 on, T.38 off and forced G.711.
- An ATA (Grandstream HT80x or Cisco SPA) with a real fax machine, carrier → ATA and ATA → carrier, with `T38Enabled` on and off.
- A T.38-capable carrier and a G.711-only carrier.
- Pass criteria: 3-page and 20-page documents, ECM on and off, and the pages and bad rows recorded.
- Messaging: Telnyx test numbers, inbound retry (same id twice → one message), status before ID, STOP and START, and an unreachable webhook (dead letter, then redeliver).

---

## 10. Addendum (2026-12-22): second gofaxserver review, for full parity

A second, deeper read of gofaxserver (call handling, queue and delivery, and the portal) adds the details below. They refine sections 4 and 7; they don't replace them.

**Status since 2026-12-21:** the fax email has a per-tenant and system-wide template (`email_templates`, kind `fax`). Nothing else in section 7 is built.

### 10.1 Sending: the renderer (F0/F3 → move the renderer into F1)

gofaxserver's portal prepares a document in two steps. The send page should copy that, because a preview of the actual fax pages is what stops bad sends.

1. **Prepare** (`POST /api/fax/prepare`, multipart):
   - Accepted inputs are PDF, TIFF, PNG and JPEG, plus DOCX and DOC when an Office converter is set. The extension and the sniffed MIME type must agree.
   - Everything becomes one **US Letter PDF**:
     - **PDF:** repaired with a re-save first. Some scanner PDFs otherwise render blank while gs still exits 0.
     - **TIFF:** converted to PDF at 204×196 dpi.
     - **Images:** decoded in Go. Anything over 4096 px is refused. The image is flattened onto white (alpha renders black otherwise), resampled to 1728×2156 and placed on a Letter page with fit mode `constrain` (default, letterbox), `fill` (crop) or `stretch`.
     - **DOCX/DOC:** POSTed to a LibreOffice converter sidecar (gotenberg-style `/forms/libreoffice/convert`, 120 s timeout). It is off unless `FAX_OFFICE_CONVERTER_URL` is set.
   - **Optional cover page:** "FAX", the date, To, From, Subject, "Pages: N (including this cover page)" and Comments. Each field is capped at 500 characters. It is skipped when every field is empty, and is prepended to the document.
   - **Page cap:** 50 pages by default, counted after the cover; over the cap returns 413. Uploads are capped at 20 MB.
   - **Previews:** one PNG per page, rendered with `gs -sDEVICE=pngmono -r204x196 -g1728x2156 -dPDFFitPage`, so they look exactly as sent. If gs exits 0 with no image, the request fails with 400 "can't be rendered to fax; re-export as a standard PDF". If gs is missing, the document is sent without previews.
   - The prepared PDF and previews are stored for 60 minutes and belong to the user who prepared them.
2. **Send** (`POST /api/fax/send {prepared_id, fax_box_id, to}`):
   - The box must be one the user may send from (section 4.3 checks).
   - The PDF is converted to the fax TIFF: `gs -q -r204x196 -g1728x2156 -dNOPAUSE -dBATCH -dSAFER -dPDFFitPage -sDEVICE=tiffg3`. The output is checked to be non-empty.
   - A **raw one-step send** (PDF or TIFF only) stays available for the API.
3. **Header and TSI** are stamped by SpanDSP (`fax_header` = the box header, else its caller ID name; `fax_ident` = the box DID), not drawn by the renderer.

CallSign improvements over gofaxserver:
- more than one recipient per send;
- A4 as well as Letter, per tenant;
- TIFF download of received faxes as well as PDF.

### 10.2 Receiving: details to keep

- **Event capture:** subscribe to `CHANNEL_CALLSTATE`, `CHANNEL_HANGUP` and `CUSTOM spandsp::rxfaxnegociateresult spandsp::rxfaxpageresult spandsp::rxfaxresult`.
  - Success is `Fax-Success=1` or `variable_fax_success=1`, and it only ever flips to true.
  - Keep the 26 `fax_*` result variables as JSON on the attempt: transfer rate, ECM, T.38 status, remote station ID, vendor, model and country, bad rows, encoding, resolution and so on. Keep one record per page from `pageresult`.
- **Set before `rxfax`:** `fax_enable_t38` and `fax_enable_t38_request` (from policy), `fax_use_ecm` and `fax_disable_v17` (only when a rule sets them), then `answer`, 1 s of silence, `fax_ident`, and **also `fax_header`** (gofaxserver forgets it on receive).
- **Media variables on every fax leg:** `jitterbuffer_msec=60:120` and `rtp_jitter_buffer_during_bridge=true`. Both can be overridden per rule.
- **T.38 by source:** a call from a T.38-capable trunk gets T.38 per policy. A call from a G.711-only source (a device or another PBX) gets T.38 off.
- **Outcomes:**
  - A zero-page failure is recorded and nobody is notified.
  - A partial reception (≥1 page) is delivered and marked failed, with a "partial" badge.
  - Success is delivered normally.

### 10.3 Negotiation policy: details the engine must keep

Section 4.2 describes the rule shape. In addition:

- **Effects** include `var_override` (any channel variable, e.g. jitter buffer or codec). Only `origination_uuid` may not be overridden.
- **Precedence:**
  - Scope: pair > dst > src.
  - Origin: manual > auto.
  - Restrictive before permissive.
  - Each attribute (T.38, ECM, V.17, each variable) is decided by the first rule that matches it.
- **Auto `dst` rules also match when the number is the caller**, so what was learned about a remote fax applies in both directions.
- **Learning:**
  - A *qualifying* softmodem failure is: not a success, and either more than one negotiation, any page with bad rows, or a T.38 status other than "negotiated".
  - Rules are added in steps: `t38_off` at the first failure, `ecm_off` at the second, `v17_off` at the third.
  - Auto rules expire after 30 days.
  - **Healing:** three successes in a row delete the number's auto rules, so T.38 is tried again.
  - **Fix:** gofaxserver never stores a failure count below the threshold. Store every count.
- **Bridge learning:** a bridged call with T.38 on that fails with `INCOMPATIBLE_DESTINATION`, `NOT_ACCEPTABLE_HERE`, `MEDIA_NEGOTIATION_FAILED`, `BEARERCAPABILITY_NOTAVAIL`, `BEARERCAPABILITY_NOTIMPL` or `FACILITY_REJECTED` adds a bridge-only `t38_off` rule.
- **Pair state (probing):** when no rule decides T.38 for a source/destination pair, alternate T.38 on and off per call for 15 minutes. **Fix:** record the T.38 status that was actually negotiated, not just the intent.
- **Within one job:** from attempt 2, if the last attempt renegotiated or T.38 was refused, force T.38 off for the rest of the job. Optional count-based fallbacks: V.17 off after N tries, ECM off after N tries.
- **Admin:**
  - rules list, edit and expire;
  - a dry run ("what would a call from A to B get?");
  - pair states, list and clear.

### 10.4 Leg tracing and live view

- **One record per leg, linked by the job:** `submission`, `reception`, `bridge`, `transmission`, `delivery` (email, webhook, inbox, extension) and `notify`. Each leg has its own call UUID, attempt number, gateway, endpoint, and the full result variables and pages. This is section 4.2's `FaxAttempt`, with `notify` added.
- **Each leg also records:** which policy rules applied, whether T.38 was used, whether it fell back to softmodem, and for bridges, the direction and whether T.38 was negotiated on each leg. Detect that from `m=image … udptl|t38` in `switch_r_sdp` and `switch_l_sdp`.
- **The job's outcome is derived from its legs:**
  1. the latest leg that isn't a delivery, submission or notify;
  2. pages = the maximum across legs.
- **Live view of faxes in progress:** phase (routed, attempting, receiving, bridging, waiting to retry, done), attempt n/m, endpoint, gateway and last error. CallSign gets this from the job and its latest leg (durable), not an in-memory map.

### 10.5 Delivery and notifications

- **Endpoint ladder:**
  - Priorities run lowest first, across endpoint types.
  - Everything at one level runs in parallel. The next level runs only if every endpoint at this level failed.
  - Priority 666 means never deliver there. 999 is the "any carrier" fallback and always runs last.
  - Number endpoints shadow tenant endpoints; the two are not merged.
- **Email kinds**, per box or endpoint:

  | Kind | Sends |
  |---|---|
  | `email_report` | Status report only |
  | `email_full` | Report plus the fax PDF |
  | `email_full_failure` | Report plus the fax PDF, only when every attempt failed |

  - Someone in `email_full` isn't also sent `email_report`.
  - The report is a small PDF table of the legs (call ID, time, status, pages, message).
  - Email is one attempt per send, to avoid duplicates.
  - Subjects and bodies come from CallSign's email templates (add `fax_sent` and `fax_failed` kinds next to `fax`).
- **Webhook:**
  - The body is JSON: the job, its legs, inbound result fields (`call_success`, `call_partial`, `call_total_pages`, `call_hangup_cause`, `call_result_text`) and the document.
  - Headers: `X-Fax-UUID`, `X-Call-UUID`, `X-Attempt`, `X-File-Bytes` and `X-File-SHA256`.
  - Timing: 10 s timeout, no redirects. Any 2xx is success; transport errors, 408, 429 and 5xx are retried; other 4xx is a permanent failure.
  - The first 1 KB of the error body goes on the leg.
  - CallSign adds a **signature** (`CallSign-Signature`, integrations doc), **retries for notifications too**, an egress check, and a signed download URL as an alternative to inline base64.
- **Notifications are suppressed for bridged calls** (nothing was stored) and for zero-page failures.

### 10.6 gofaxserver behaviour not to copy

1. The queue is in memory with unlimited concurrency, so a restart loses jobs. CallSign uses a DB queue with leases and channel caps (section 4.3).
2. A comma-separated "failover" dialstring makes FreeSWITCH ring every gateway **at once**. CallSign uses `|` for sequential failover, or one gateway per attempt.
3. `origination_uuid` is the job UUID on every attempt, so parallel attempts collide and the attempt's call UUID doesn't match the channel. CallSign uses a new UUID per attempt.
4. The retry delay is capped at 60 s, so longer backoffs are ignored. CallSign uses 1 m, 5 m, 15 m with jitter.
5. `GET /fax/status` isn't scoped to the tenant, and the upload handler panics on a caller number that belongs to another tenant.
6. The notify webhook sends the report PDF as `file_data` instead of the fax. Webhooks are unsigned, and notifications are never retried.
7. There is no loop guard: a fax arriving from a carrier for an unknown number is sent back out to the carriers. CallSign drops it, with a reception leg recording why.
8. It decides whether to bridge an API job by substring-matching the endpoint name.

### 10.7 Revised order of work

Each step is its own PR, tested live on the FreeSWITCH stack with a loopback `txfax` → box DID → `rxfax`.

1. **F1a — receive and the mailbox:** ✅ done (2026-12-22). gs moves to F1b, since the received-fax PDF is pure Go. Tested live with a loopback `txfax` → `faxbox-<id>` → `rxfax`: a 2-page fax was received, turned into a PDF and emailed, with its reception and email legs and journey steps; a call with no fax was recorded as failed and nobody was emailed.
   - Storage root and a startup visibility check; gs in the API image.
   - The `FaxAttempt` legs table.
   - The `fax_box` destination and the ESL `fax` module (`receive` mode) with full event capture.
   - TIFF→PDF in pure Go (PDF supports fax compression natively).
   - Inbox: list, view, download as PDF or TIFF, read/unread, delete.
   - Email delivery with the template. The journey step.
2. **F1b — send:** ✅ done (2026-12-22).
   - The renderer and two-step prepare/preview/send (10.1), with multiple recipients.
   - The durable worker.
   - `txfax` through the tenant's outbound routes, with real results and per-attempt legs.
   - Retries and permanent causes. Cancel, retry and forward.

   > **Notes**
   > - **Renderer:** Ghostscript is now in the API image. PDF, TIFF, PNG and JPEG are handled in-process; Word needs `FAX_OFFICE_CONVERTER_URL`. Pictures are dithered when they have midtones. Paper is Letter for US/CA/MX tenants and A4 otherwise, unless the sender picks one.
   > - **Worker:** jobs are claimed with a lease, with global (`FAX_MAX_CHANNELS`, default 4) and per-tenant (`FAX_MAX_CHANNELS_PER_TENANT`, default 2) channel caps.
   >   - Gateways rotate between attempts.
   >   - Backoff is 1, 5 and 15 minutes (±20%), for at most 4 attempts. Causes such as `NO_ROUTE_DESTINATION` end the job at once.
   >   - Fax calls are capped: received calls at one hour; sent calls at two minutes plus three per page.
   >   - `FAX_T38=off|accept` keeps faxes on audio until F2a's per-number policy exists.
   > - **Fixed along the way:**
   >   - `originate` splits its arguments on spaces, so the socket app is quoted. Unquoted, it ran without `async full`, and any fax over a minute stalled.
   >   - Calls the PBX places itself now show the caller ID they were sent with in call records and journeys.
   > - **Tested live** through a loopback gateway into a second fax box:
   >   - 1-, 2- and 3-page faxes sent over T.38 at 14400 bps and arrived intact. The 3-page one, with a dithered picture, took 5m40s.
   >   - An unknown number failed at once with its reason.
   >   - Cancel and resend worked from the UI.
   > - **Deferred:**
   >   - emails to the sender about the outcome (done in F2b);
   >   - per-page policy and ECM choices (F2a).
3. **F2a — negotiation policy:** ✅ done (2026-12-23). Rules, pair state, learning, healing and in-job escalation (10.3). Admin UI and dry run. Replaces `RetryStrategy`.

   > **Notes**
   > - **Engine:** `services/fax/policy`, written fresh from 10.3.
   >   - Tables: `fax_policy_rules` (tenant or system-wide), `fax_pair_states` and `fax_number_healths`.
   >   - Numbers are compared in E.164 form.
   >   - Effects: T.38, ECM and V.17 on or off, and `set_var` for any channel variable except the PBX's own wiring (`origination_uuid`, `callsign_app`, `fax_attempt_id`, `domain_name`).
   >   - Precedence: scope (pair, then dst, then src); then manual over learned; then tenant over system; then off over on.
   > - **Learning:** per tenant, about the remote number.
   >   - Every qualifying failure is counted, and successes count only for numbers with a history.
   >   - Failures 1 to 3 add T.38 off, then ECM off, then V.17 off. Learned rules last 30 days.
   >   - Three successes in a row heal the number.
   >   - Bridge learning (`LearnBridgeFailure`) is written and tested; F2c will call it.
   > - **Probing:** only after a failed call, within 15 minutes, between the same two numbers, and only when no rule decides T.38. The T.38 setting actually negotiated is what's recorded.
   > - **Within a job:** once an attempt renegotiates or has T.38 refused, T.38 stays off for the rest of the job. V.17 goes off after `FAX_RETRY_V17_OFF_AFTER` failed attempts (default 2), and ECM after `FAX_RETRY_ECM_OFF_AFTER` (default 0, never).
   > - **Each leg records:** what was asked for (`policy`, e.g. "t38 off (rule 4), ecm on, v17 off (retry)"), the rule IDs, and whether T.38 was requested.
   > - **Admin:** a Negotiation tab on the fax page.
   >   - Try a call (dry run, including retries); rules (add, edit, delete; editing a learned rule makes it manual); learned numbers (forget); recent calls between numbers (clear).
   >   - System-wide rules can be created through the API by system admins (`"system": true`). The UI shows them read-only.
   > - **Retired:** the old in-memory fax manager and its `gofaxlib` helpers. Nothing fed them jobs.
   > - **Fixed along the way:** a restart now marks faxes that were being received as failed ("Interrupted by a restart"). Before, they stayed "receiving" for ever.
   > - **Tested live** through the loopback:
   >   - a manual T.38-off rule put both sides on audio;
   >   - a fax cut off mid-transfer taught T.38 off on both sides;
   >   - its third attempt ran with V.17 off and delivered all 5 pages.
4. **F2b — delivery:** ✅ done (2026-12-23). The endpoint ladder, email kinds, signed and retried webhooks, store-and-forward to an extension, and notify legs (10.5).

   > **Notes**
   > - **Engine:** `services/fax/delivery` plans each finished fax's deliveries as `fax_deliveries` rows; the fax worker runs them every few seconds. Every try is also a leg on the job: `delivery` for received faxes, `notify` for a sent fax's outcome.
   > - **Events:** `received` (a fax arrived, including part of one), `sent` and `failed` (a sent fax's final outcome). Nothing is sent for a reception with no pages or a cancelled send.
   > - **Off the ladder:** a box's notify addresses get every received fax (as before), and the person who sent a fax gets an email per the box's `notify_sender`: `failure` (default), `always` or `off`. A failure email carries their document.
   > - **Ladder:** endpoints of a box replace the tenant's, per kind of fax (a box with only "received" endpoints still uses the tenant's "sent" ones). Lowest priority first; every endpoint at a priority runs at once; the next priority runs only when all of them failed, and the rest are marked "not needed" once one delivers. 666 never delivers. Global endpoints are left for F2c.
   > - **Email kinds:** `full` (the fax, or for a sent fax the report and the document), `report` (a one-page PDF table of the calls) and `full_failure` (only when sending failed). An address in a full email isn't also sent the report. Email is tried once. New templates `fax_sent` and `fax_failed`; the `fax` template gains `{attachment_note}`.
   > - **Webhooks:** JSON (`fax.received`, `fax.sent`, `fax.failed`) with the job, its call legs and the flat `call_*` result fields. Headers `X-Fax-UUID`, `X-Call-UUID`, `X-Attempt`, `X-File-Bytes`, `X-File-SHA256` and `CallSign-Signature: t=<unix>,v1=<hex HMAC-SHA256 of "t.body">`. 10 s timeout, egress-checked, no redirects. 2xx delivers; transport errors, 408, 429 and 5xx retry after 10 s, 1 m, 5 m, 15 m, 30 m and 1 h (7 tries); other answers fail at once. The first 1 KB of the reply goes on the leg.
   > - **Document:** a link valid for 7 days (`/api/fax/documents/<token>`, no login) when `PUBLIC_URL` is set, otherwise inline base64; an endpoint can ask for inline.
   > - **Secrets:** one per webhook, shown once on create and on "New secret"; the list shows only a hint. Webhooks about sent faxes retry the same way.
   > - **Extension:** sends a received fax on to the fax machine on an extension (`user/<ext>@<domain>`) over audio with ECM, tried after 1, 5 and 15 minutes when it fails.
   > - **Admin:** a Delivery tab on the fax page (every box) and in each box (its endpoints and the sender setting): add, edit, test, new secret, delete. The fax viewer shows each delivery's state and has "Deliver again".
   > - **Tested live** through the loopback: a 404 webhook failed, the next rung got a 500 then delivered on its retry with a valid signature and a working document link, the email rung after it was skipped; sender and tenant notices arrived with the report PDF; a fax was sent on to a device registered as extension 1001, and an unanswered try was retried and delivered.
5. **F2c — bridging:** ✅ done (2026-12-23). A box can pass calls to a fax machine on an extension, an extension can be marked as a fax machine that sends out through the carrier, and failed bridges teach the policy.

   > **Built:**
   > - **Carrier → fax machine:** a box's *inbound mode* is `receive` (store it, as before) or `ring_extension` (bridge the call to the fax machine on the box's extension). The policy (`policy.Bridge`, caller → the box's number) picks one of three modes:
   >   - *gateway*: T.38 with the carrier, audio with the fax machine. `sip_execute_on_image=t38_gateway self nocng` on the carrier's leg starts the gateway when the carrier switches to T.38;
   >   - *passthrough*: the fax machine's device takes T.38 (`t38_enabled`), so `t38_passthru` on both legs;
   >   - *audio*: T.38 off by policy; jitter buffer on both legs.
   > - **Fax machine → carrier:** an extension with *This extension is a fax machine* gets `callsign_fax_line` in the directory. Every outbound route then hands its calls to the fax module (`fax_mode=bridge_out`), which picks the route itself (toll allow honoured, gateway failover) and bridges.
   > - **Records:** a bridged call is a fax job in phase `BRIDGED`, with a `bridge` leg naming the mode, target, gateway and whether T.38 was used (FreeSWITCH's `has_t38`). The PBX keeps no copy, so bridged jobs never deliver or notify. The call's journey gets "Fax passed through" / "Fax not passed through".
   > - **Learning:** the first failed bridge out calls `LearnBridgeFailure`; when that learns something, the call is tried once more with the new decision.
   > - **Restarts:** jobs left "bridging" are marked failed.
   >
   > **Found in testing (FreeSWITCH):**
   > - `t38_gateway` only works on the leg that owns the bridge. Run on the leg the bridge dialled, it can't take that leg out of the bridge and hangs up within 100 ms. Started with `execute_on_answer`, it resets the channel while the bridge is still connecting, and the bridge fails.
   > - A fax line's call is held by the fax module's socket, which can't run an app until the bridge ends. A gateway started from outside (`uuid_broadcast`, `bridge_pre_execute_aleg_app`) never sees the carrier's T.38 re-invite and the far end times out. So a fax line calling out stays on audio end to end. The carrier's T.38 re-invite is refused at once and the fax carries on over G.711. The leg's mode reads `line_audio`. A fax machine whose device takes T.38 gets passthrough instead.
   > - `answer_epoch` is only set at hangup; `answered_time` and `has_t38` are set while the call is up.
   >
   > **Tested live (loopback carrier, a registered fake fax machine):** carrier → fax machine with T.38 from the carrier: 1 page at 14 400 over audio to the machine, leg "T.38 from the carrier, audio to the fax machine", no deliveries planned. Fax line → carrier with a receiver asking for T.38: 1 page at 14 400 over audio, route and gateway recorded in the journey.
   >
   > **Still open:** global (system) endpoints; T.38 gateway for fax lines calling out (needs the call to arrive outside the fax socket, for example a dialplan bridge with the module watching from a second socket).
6. **F3 — operations**, in four parts:
   - **F3a — live view, retention, drain:** ✅ done (2026-12-23).
     > - **Live view:** a *Live* tab on the Fax Server page (the Pending card opens it) lists the faxes in progress: queued, sending, waiting to retry, being received or passed to a fax machine. Each row shows the box, attempt n of m, the gateway of the latest call leg, when it started and the last error, and outgoing ones can be stopped. It refreshes every 3 s from `GET /api/fax/active` (`{draining, faxes}`), which reads jobs and legs, not memory. The leg trace is the viewer's list of legs (F1a).
     > - **Retention:** each box's *Keep faxes for (days)* (default 90; 0 keeps them for good) is applied hourly by the fax worker. Finished faxes past it are deleted with their legs, deliveries, page results and documents. A box left blank, and faxes with no box or whose box was deleted, follow the tenant's *Keep faxes for* setting (90 days by default). Deleting one fax by hand uses the same code.
     > - **Drain:** on SIGTERM the API stops claiming queued faxes and turns new fax calls away with `NORMAL_TEMPORARY_FAILURE`, so the carrier tries again. The call history says "Fax server restarting". It then waits up to `FAX_DRAIN_SECONDS` (default 120) for faxes in progress before stopping. The compose file gives the api container a 150 s stop grace period. Queued faxes stay queued for the next process.
     > - **Tested live:** a 6-page fax being received while the API restarted finished, with all pages; shutdown waited 40 s. A second fax call during the drain was refused with a temporary failure. A 200-day-old fax was deleted on the first purge, and newer ones were kept.
   - **F3b — fax detection on voice numbers:** ✅ done (2026-12-23).
     > - **Setting:** a number's *Fax detection* (`fax_detect_box_id`) names one of the tenant's enabled fax boxes. It's not offered for a number that already goes to a fax box, and is checked on save.
     > - **Dialplan:** the number's inbound entry answers the call and runs `spandsp_start_fax_detect transfer 'faxbox-<id> XML <domain>' 6`, then `sleep 5000` and `spandsp_stop_fax_detect`, before its own destination. Fax tones (CNG) move the call to the box, where the fax module receives it as usual. Any other call goes on to the destination after 5 s of silence. With the fax module off, there's no detection.
     > - **UI:** the numbers table's Edit opens the number page. That page was rewritten to use the real fields (description, caller name prefix, recording, enabled) and gained the fax detection choice. The table marks numbers that listen for faxes.
     > - **Tested live (SIP loop):** a fax to a number routed to extension 1001 was detected within 1 s. It was received into the box with T.38 negotiated: 1 page at 14 400. A silent voice call reached extension 1001 after the 5 s window. Over a loopback channel, reception fails if the box asks for T.38: loopback channels can't switch to T.38. That's a test-channel limit, not a product one.
   - **F3c — email-to-fax:** ✅ done (2026-12-23).
     > - **Setting:** each box has an *Email to fax* tab (`fax_mailboxes`, one per box): IMAP server, TLS / STARTTLS / none, login, folder, allowed senders (addresses or `@domain`) and whether the email's text goes on a cover page. The password is write-only. It's sealed with the server's encryption key when `ENCRYPTION_KEY` / `ENCRYPTION_SALT` are set. *Test connection* logs in and counts unread mail. Deleting a box deletes its mailbox. API: `GET`/`PUT /api/fax/boxes/:id/mailbox`, `POST …/mailbox/test`.
     > - **Polling:** every minute the API checks each enabled mailbox. It takes up to 10 unread emails per check, reads them without marking them, and marks each read once handled. An email that failed on our side (renderer missing, database error) stays unread for the next check. Emails over 30 MB get a reply instead.
     > - **Rules:** the sender must be on the list. Email the receiving server marked forged (DMARC fail, or SPF fail without a passing DKIM signature) is ignored. Numbers come from a plus address (`fax+15551234567@…`) or the start of the subject (`555-123-4567, 555-765-4321 Contract`). A subject word needs 7 or more digits to count as a number. A half-written number after a comma is an error rather than text. The rest of the subject is the fax's subject.
     > - **Sending:** attachments are rendered like portal faxes (PDF, Word, images, TIFF; page size from the tenant's country) with an optional cover page: sender name, box number, subject, the email's text. They're queued from the box with source `email`. Queueing is shared with the portal (`services/fax/outbox`). The sender's address is kept on the job (`sender_email`), so sender notices (F2b) go to it.
     > - **Replies:** an allowed sender whose email can't be faxed (no number, no attachment, a file that can't be rendered, too large) gets a reply saying why, through the tenant's mail server. Unknown and forged senders get nothing.
     > - **Tested live (test IMAP server):** four emails in one check. A PDF with a note was faxed as 2 pages: a cover with the sender, number, subject and note, then the document. The sender notice was addressed to the email sender. A stranger and a forged sender were ignored. An email with no attachment got a reply. Nothing was faxed twice on the next check.
   - **F3d — public API:** ✅ done (2026-12-23), with the first part of API keys (integrations step 2).
     > - **API keys:** Tenant Settings → *API keys*. Each key has a name, scopes (`faxes:send`, `faxes:read`), optionally a list of fax boxes, allowed addresses (IPs or CIDRs) and an expiry. The token (`csk_<8 hex>_<43 base62>`) is shown once; only its SHA-256 is stored, and it's found by its prefix. Revoking keeps the key listed. Each key may make 10 requests a second with bursts of 50 (`RateLimit-*` headers, 429 with `Retry-After`). Calls are audit-logged under the key's name, with documents sent as base64 cut short.
     > - **Keys work only on `/api/v1`**, and portal logins don't work there. This differs from the design (which had `RequireAuth` accept both): the portal's routes check user roles, which keys don't have. The client address for the IP limit is the connection's, or `X-Forwarded-For` only from `TRUSTED_PROXIES`.
     > - **Endpoints:** `GET /api/v1/fax-boxes`, `GET/POST /api/v1/faxes`, `GET /api/v1/faxes/{id}` (UUID), `GET …/{id}/document?format=pdf|tiff`, `POST …/{id}/cancel`. Sending takes JSON (documents in base64, optional cover) or a multipart form, renders like the portal and queues one fax per number (source `api`, labelled with the key). Lists are newest first with cursor paging and filters (direction, status, box, since). Errors are RFC 7807 problems with a stable `code`. POSTs honour `Idempotency-Key` for 24 hours (a multipart retry with a new boundary still matches). The OpenAPI 3.1 description is at `/api/v1/openapi.json`, linked from the keys page. The fax module gates the fax endpoints.
     > - **Tested live:** a JSON send to two numbers queued two 2-page faxes (cover plus document). The retry with the same Idempotency-Key replayed the answer without queueing more. Reading a fax, its PDF and TIFF, and paging worked. The key was refused on a portal route, and a portal login on `/api/v1`. A revoked key was refused at once. Keys were made and limited to a box from the settings page.
     > - **Still open:** system (MSP) keys, the rest of the design's scopes and endpoints, constraint types beyond fax boxes, and dropping the unused `users.api_key` column.

The licence question (section 6) still applies to *copying* gofaxserver code. Writing it fresh from this spec avoids it.
