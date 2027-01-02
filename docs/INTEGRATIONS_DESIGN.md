# Integrations: API keys, event webhooks, request feature codes and scheduled calls — 2026-12-21

**Status:** design, nothing in this document is built yet.
**Companion docs:** `docs/MESSAGING_CONNECTORS_DESIGN.md` (SMS/MMS), `docs/FEATURE_PARITY_PLAN.md` (sections 2.1–2.3 define modules, settings and typed feature codes, which this design builds on).

## 0. Summary

"Hospitality" stops being a product area with its own tables and screens. Instead CallSign gets five generic integration capabilities. Each is configured on its own per tenant, and none is tied to one industry; a hotel, a clinic, a call centre or a billing system picks the ones it needs (section 9). Hospitality appears in this document only as an example use:

| # | Generic capability | Example: a hotel | Example: other tenants |
|---|---|---|---|
| 1 | **Scoped API keys** | The PMS gets a key that can only rename room extensions, reset voicemail and read CDRs | CRM, billing, provisioning scripts, Zapier-style tools |
| 2 | **Event webhooks** (`call.*`, `cdr.created`, `voicemail.*`, …) | Room call billing, "guest called front desk" | Screen pops, analytics, missed-call follow-up, compliance logging |
| 3 | **Request feature codes** (a code that sends a request to a connector and can act on the answer) | Maid status `*21`, minibar `*22<item><qty>` | "Open the door" `*55`, "page the on-call tech", "log a site visit" |
| 4 | **Scheduled calls** (one-off or recurring, with outcome events) | Wake-up calls | Reminders, lone-worker check-ins, appointment confirmations |
| 5 | **Call requests API** (originate) | Front desk "connect room 204 to housekeeping" | Click-to-call, callback requests, automated notifications |

Plus three focused capabilities that came up from the hotel case and are useful to anyone:

- rename an extension (caller ID name and directory name),
- clear a mailbox and set its PIN, combined into a **reset** action,
- voicemail **without a PIN from the extension's own phone**, decided by the phone's SIP authentication, not by caller ID.

All outbound HTTP goes through one **connector** object (URL + auth + signing + retry policy), so a feature code, a webhook subscription, a scheduled-call outcome and an SMS custom connector configure their destination the same way.

---

## 1. What exists today (code survey)

| Area | Today | Problem |
|---|---|---|
| API auth | JWT only (`middleware/auth.go:105`). `User.APIKey` is generated (`models/user.go:59`) but nothing reads it. | No machine-to-machine auth, no scopes, no way to give a PMS limited access. |
| Webhook feature code | `webhook.call` (`models/feature_functions.go:382`, `featurecodes/custom.go:45`): GET/POST a templated URL, play a tone. | No auth, no body, no signature, no retries; blocks the call up to 5 s. ~~No SSRF guard~~ fixed: private and local addresses are now refused (`utils/egress`, see section 10). |
| Call events | ESL subscribes to `CHANNEL_CREATE/ANSWER/BRIDGE/UNBRIDGE/HANGUP_COMPLETE/…` (`services/esl/manager.go:74`) and feeds the live operator panel. | Not published anywhere outside. `CHANNEL_HOLD` / `CHANNEL_UNHOLD` aren't subscribed. |
| CDR | `models/cdr.go` `CallRecord`, filled from `xml_cdr` posts. | ✅ Billing fields added (2026-12-23): `billable_sec`, `hold_seconds`, `account_code`, `call_class`, `outbound_route`, `gateway_name`. |
| Wake-up calls | `POST /live/wakeup/schedule` runs `sched_api … originate … &playback()` (`handlers/live_handlers.go:200`). `HotelRoom.WakeupTime` is a column. | Lost when FreeSWITCH restarts; no retry, snooze, confirmation or outcome; no feature code; nothing tells the PMS what happened. |
| Hospitality | `HotelRoom` (`models/hospitality.go`) duplicates extension data (number, guest name, DND, caller ID); check-in/out handlers; `Hospitality.vue` with unbound star-code inputs. | Two sources of truth for the same phone. |
| Voicemail PIN skip | Feature-code param `pin = skip_own`. "Own" was `mailbox == Caller-Caller-Id-Number`; now it's the SIP-authenticated extension (`models/auth_identity.go`). | Fixed for voicemail. Still only configurable per feature code, not per mailbox. |
| Extension / mailbox edits | Full CRUD under the admin JWT API. | Fine for the UI; too broad to hand to a third party. |

---

## 2. Scoped API keys

### 2.1 Model

```go
type APIKey struct {
    ID          uint
    UUID        uuid.UUID
    TenantID    *uint          // nil = system key (system admins only)
    Name        string         // "Opera PMS", "Billing export"
    Prefix      string         // first 8 chars, shown in the UI: "csk_3f9a2b1c"
    SecretHash  []byte         // sha256(secret); the secret is shown once at creation
    Scopes      pq.StringArray // see 2.2
    Constraints datatypes.JSON // see 2.3
    AllowedIPs  pq.StringArray // CIDRs; empty = any
    ExpiresAt   *time.Time
    LastUsedAt  *time.Time
    LastUsedIP  string
    CreatedBy   uint
    RevokedAt   *time.Time
}
```

- Token format: `csk_<prefix>_<32 random bytes, base62>`. Looked up by prefix, compared by constant-time hash. Never stored in plain text; the existing `User.APIKey` column is dropped.
- Sent as `Authorization: Bearer csk_…`. `RequireAuth` tries JWT first, then API key, and puts the same `tenant_id` local in the context, plus `auth_kind=api_key` and the scope set.
- **System keys** (`TenantID = nil`) must name the tenant on each request (`/v1/tenants/{tenant}/…`) and can be limited to a tenant list in constraints. This is the reseller/MSP case.
- Every call made with a key is written to the audit log with the key name, not a user.
- Rate limit per key (token bucket, default 10 req/s, burst 50), returned as `RateLimit-*` headers.

### 2.2 Scopes

`resource:action`. A key gets only what it lists; there is no implied "admin" scope.

| Scope | Allows |
|---|---|
| `extensions:read` | List/get extensions (number, name, status, tags, registration state) |
| `extensions:rename` | `PATCH /v1/extensions/{ext}` with `display_name` / `caller_id_name` only |
| `extensions:write` | Full extension edit (admin integrations) |
| `extensions:state` | DND, call forward, class of service (outbound restriction) |
| `voicemail:read` | Mailbox status, message list, message audio |
| `voicemail:manage` | Clear mailbox, set PIN, reset greeting, `reset` action |
| `calls:read` | Live calls |
| `calls:originate` | `POST /v1/calls` (section 6) |
| `calls:record` | `POST` and `DELETE /v1/calls/{id}/record`: start and stop recording a live call, by the `call_id` of its events (built 2026-12-26). Never stops an automatic recording |
| `calls:control` | Hang up / transfer / hold a live call |
| `cdr:read` | `GET /v1/cdr`, `GET /v1/cdr/{id}` |
| `schedules:write` | Scheduled calls (section 5) |
| `webhooks:manage` | Create/edit event subscriptions and connectors for this tenant |
| `messages:send`, `messages:read` | Texting threads, their texts and attachments, sending, resolve/assign (`/v1/threads`, `/v1/messages`; `SHARED_INBOX_DESIGN.md` §3 step 6). Not for keys with extension or fax box limits |
| `directory:read` | Contacts / dial-by-name directory |

A key is always just a list of scopes plus constraints, chosen by the admin. The UI may offer a few generic starting points (*Read-only CDR*, *Click-to-call*, *Full admin*) that pre-tick boxes the admin then edits; they aren't stored on the key and have no special behaviour.

### 2.3 Constraints (resource limits)

Scopes say *what kind* of thing; constraints say *which* things:

```json
{
  "extensions": { "tags": ["room"] },         // or "numbers": ["2000-2999"], or "ids": [...]
  "originate":  { "max_concurrent": 4, "allow_external": false },
  "tenants":    [12, 14]                        // system keys only
}
```

A PMS key with `extensions:rename` + `{"extensions":{"tags":["room"]}}` can rename room phones and nothing else; renaming the CEO's extension returns 403 `out_of_scope`.

This needs **extension tags** (`extensions.tags text[]`): free-form labels the tenant chooses (`room`, `lobby`, `ward-3`, `sales`). API key constraints, webhook filters and settings can target a tag. CallSign gives no tag any built-in meaning.

### 2.4 Public API surface

Versioned and separate from the UI's API, so the UI can change freely:

- Base: `/api/v1/…`, JSON, cursor pagination (`?cursor=&limit=`), RFC 7807 errors (`{"type","title","status","code","detail"}`), `Idempotency-Key` header honoured on every POST.
- Mounted handlers reuse the internal ones where the shape is right; the v1 layer is a thin adapter with its own request/response structs so internal renames don't break integrators.
- OpenAPI 3.1 spec generated from the v1 structs, served at `/api/v1/openapi.json`, rendered in the portal ("API" page under tenant settings, next to key management).
- Module gating applies: `/v1/voicemail/*` returns 403 `module_disabled` when voicemail is off, exactly as the UI API does.

---

## 3. Connectors (one outbound HTTP destination)

Everything that calls *out* references a connector instead of carrying its own URL.

```go
type Connector struct {
    ID, TenantID (*uint, nil = system-wide, usable by tenants it's shared with)
    Name        string
    Kind        string     // "http" (now); later "email", "slack", "teams"
    URL         string     // base URL; feature codes and subscriptions may append a path
    Method      string     // POST default
    Auth        ConnectorAuth   // below, secrets encrypted with services/encryption
    Headers     map[string]string // static extra headers (values may be secret)
    Signing     bool       // HMAC signature header, default on
    TimeoutMS   int        // default 5000, max 15000
    Retry       RetryPolicy// max attempts, backoff, give-up-after
    BodyFormat  string     // "callsign" (default envelope) | "template"
    BodyTemplate string    // text/template, only when BodyFormat=template (legacy PMS)
    Enabled     bool
}

type ConnectorAuth struct {
    Type string // none | bearer | basic | header | oauth2_client_credentials | mtls (later)
    // bearer: Token; basic: Username, Password; header: Name, Value;
    // oauth2: TokenURL, ClientID, ClientSecret, Scopes, Audience (token cached until expiry)
}
```

**Signature** (always available, independent of auth): `CallSign-Signature: t=<unix>,v1=<hex hmac_sha256(secret, t + "." + body)>`, with a per-connector signing secret shown once and rotatable (two secrets valid during rotation). Receivers reject stale `t` (> 5 min).

**Egress safety** (fixes the current `webhook.call` SSRF):
- Only `https://` for tenant connectors by default; `http://` needs a system setting.
- Resolve DNS once, reject loopback, link-local, RFC 1918, CGNAT, ULA and metadata addresses (`169.254.169.254`, `fd00:ec2::254`), and dial the vetted IP (no re-resolution between check and connect).
- System admins can allow specific private CIDRs (on-prem PMS on the hotel LAN) per tenant.
- No redirects followed across hosts; response bodies capped at 64 KB.

**UI:** Tenant Settings → Integrations → Connectors: form with an auth-type switch, "Send test event" button that shows the request, the response and the timing.

---

## 4. Event webhooks

### 4.1 Subscriptions

```go
type EventSubscription struct {
    ID, TenantID (*uint; nil = system subscription across tenants)
    ConnectorID uint
    Path        string          // appended to the connector URL, optional
    Events      pq.StringArray  // ["call.ended","cdr.created"] or ["call.*"]
    Filter      datatypes.JSON  // {"extension_tags":["room"],"direction":["outbound"],"external_only":true}
    Enabled     bool
    // health
    ConsecutiveFailures int
    DisabledReason      string   // auto-disabled after N failures over 24h, admin notified
}
```

### 4.2 Envelope

```json
{
  "id": "evt_01JG8Z6Q…",             // unique, use for de-duplication
  "type": "call.ended",
  "version": 1,
  "occurred_at": "2026-12-21T14:03:11.482Z",
  "tenant": { "id": 12, "domain": "grand-hotel.example.com" },
  "sequence": 7,                      // per call_id, lets receivers order events
  "data": { … }                       // type-specific, below
}
```

### 4.3 Event catalogue

| Event | Source | Key `data` fields |
|---|---|---|
| `call.started` | `CHANNEL_CREATE` of the first leg | `call_id`, `direction` (inbound/outbound/internal), `from`, `to`, `extension`, `did` |
| `call.ringing` | `CHANNEL_PROGRESS[_MEDIA]` / bridge attempt | `call_id`, `ringing_extension` |
| `call.answered` | `CHANNEL_ANSWER` / `CHANNEL_BRIDGE` | `call_id`, `answered_by` (extension / queue agent / IVR / voicemail) |
| `call.held` / `call.resumed` | `CHANNEL_HOLD` / `CHANNEL_UNHOLD` (add to subscriptions) | `call_id`, `held_by` |
| `call.transferred` | the transferring leg's hangup (`transfer_destination`, or `transfer_to` / `refer_uuid` for attended) | `call_id`, `transferred_by`, `transfer_to`, `transfer_type`, `consult_call_id` (attended) |
| `call.ended` | `CHANNEL_HANGUP_COMPLETE` of the last leg | `call_id`, `hangup_cause`, `duration`, `billsec`, `disposition` |
| `call.limit_reached` | An extension or the company reached a call limit | `extension` (empty for the company), `limit` (in words), `calls`, `minutes`, `last_number`, `stopped` (more are refused) |
| `call.emergency` | Any leg going to an emergency number | `call_id`, `number`, `extension`, `caller_name`, `callback`, `location` (`name`, `address`), `test` (true for 933) |
| `cdr.created` | after the xml_cdr post is stored | The billing record, 4.4. With `result`, `note` and `note_by` when written during the call, and `survey` when the caller answered one |
| `call.updated` | the note or result of a call that ended changed | The same record |
| `voicemail.received` | voicemail module | `mailbox`, `message_id`, `from`, `duration`, `audio_url` (signed, expiring), `transcript` (when built) |
| `voicemail.transcribed` | transcription module (built 2026-12-23) | `message_id`, `mailbox`, `from`, `text`, `language`, `segments`, `trigger` (automatic or on_demand), `provider`, `audio_url` |
| `recording.transcribed` | transcription module (built 2026-12-23) | `recording_id`, `call_id`, `direction`, `from`, `to`, `extension`, `duration`, `text` (one line per turn), `segments` (with `speaker`), `trigger`, `provider`; matched on the call's numbers |
| `voicemail.summarized` | transcription module (built 2026-12-23) | `message_id`, `mailbox`, `from`, `duration`, `summary` (`summary`, `caller_name`, `callback_number`, `action_items`, `urgency`), plus the tenant's own fields, `template`, `template_version`, `custom_version` and `custom_fields` (key, label, type), `model`, `provider`, `from_parts`, `trigger` |
| `recording.summarized` | transcription module (built 2026-12-23) | `recording_id`, `call_id`, `direction`, `from`, `to`, `extension`, `duration`, `summary` (`summary`, `action_items`, `sentiment`, `topics`), plus the tenant's own fields, `template`, `template_version`, `custom_version` and `custom_fields` (key, label, type), `model`, `provider`, `from_parts`, `trigger`; matched on the call's numbers |
| `voicemail.deleted`, `voicemail.mwi_changed` | voicemail module | `mailbox`, `new`, `saved` |
| `extension.updated` | API layer | `extension`, `changed` fields |
| `extension.dnd_changed`, `extension.forward_changed` | feature codes + API | `extension`, `enabled`, `destination` |
| `registration.changed` | sofia register/unregister | `extension`, `endpoint` (device/app), `state` |
| `feature_code.request` | request feature codes, section 5 | see 5 |
| `account_code.check` | a code entered for a routing rule ([ROUTING_RULES_DESIGN.md](ROUTING_RULES_DESIGN.md)) | see there |
| `schedule.call_completed` / `schedule.call_failed` | scheduled-call worker | `schedule_id`, `extension`, `outcome` (confirmed / answered / snoozed / no_answer / busy) |
| `message.received`, `message.sent`, `message.status` | messaging | see messaging doc |

**Call identity:** `call_id` is CallSign's own id for the whole call (the A-leg `uuid`, carried to B-legs as `callsign_call_id`). Receivers never need to reason about FreeSWITCH legs.

### 4.4 `cdr.created` (call billing)

```json
{
  "cdr_id": 88412,
  "call_id": "8c3e…",
  "direction": "outbound",
  "classification": "long_distance",      // internal | local | long_distance | international | toll_free | emergency | premium
  "extension": "2104",
  "extension_tags": ["room"],
  "from": "+15125550104", "to": "+12125550199",
  "account_code": "2104",                  // or a code the caller entered
  "started_at": "…", "answered_at": "…", "ended_at": "…",
  "duration": 412, "billsec": 398, "hold_seconds": 12,
  "disposition": "answered", "hangup_cause": "NORMAL_CLEARING",
  "gateway": "carrier-a", "outbound_route": "US long distance",
  "recording_url": null
}
```

CallSign reports and classifies; it does **not** rate. The PMS or billing system owns tariffs. The `external_only` filter keeps internal calls off the wire.

CDR changes this needs: add `billsec`, `hold_accum_seconds`, `account_code`, `classification`, `outbound_route_id`, `gateway` to `CallRecord`, filled from the FreeSWITCH variables of the same names (`billsec`, `hold_accum_seconds`, `accountcode`) and from the outbound route that matched (routes gain a `classification` field).

### 4.5 Delivery

- **Outbox:** the code that raises an event writes a row to `event_outbox` (same DB transaction when there is one). A worker fans it out to matching subscriptions as `event_deliveries` rows. Nothing is sent from inside a call-handling goroutine.
- **At-least-once**, retries with exponential backoff and jitter (10 s, 1 m, 5 m, 30 m, 2 h, 6 h; give up at 24 h). 2xx = done; 410 = disable the subscription; 4xx other than 408/429 = no retry.
- **Ordering:** best-effort per `call_id`; `sequence` lets receivers re-order.
- **Retention:** deliveries kept 14 days; UI shows the log per subscription with request, response, status and a **Redeliver** button.
- **Polling fallback:** `GET /v1/events?after=<id>` returns the same envelopes for receivers behind firewalls (hotel LAN PMS) — same scope check as the subscription would need.
- **Live stream (later):** a WebSocket/SSE `GET /v1/events/stream` for screen pops, using the existing `services/websocket` hub.
  > **Built (2026-12-24), as pull subscriptions.** Events are only kept when a subscription wants them, so a feed is a subscription with *Keep for an API key to read* (`pull: true`, no connector) and the usual filters. The worker gives it no deliveries; `GET /v1/events?subscription=<id>&after=<cursor>` reads the outbox directly (`events:read`), with `limit`, `wait` (a long poll, up to 30 s) and `after=latest`. `GET /v1/events/stream` sends the same feed as server-sent events (cursor as `id`, `Last-Event-ID` resumes, a ping every 15 s, at most 3 per key, closes after an hour or when the key or feed stops being usable). It reads the database each second rather than the websocket hub, so it works whichever API process raised the event.
  > - The cursor is the outbox row id. The newest 2 seconds are held back, because ids are taken before commit and a slower insert could otherwise land behind a reader. Requests sent straight to one connector (feature codes) are marked `direct` and never appear in feeds.
  > - Keys limited to extension tags or fax boxes can't read feeds (403), because events aren't filtered by those limits yet. Any `events:read` key of the tenant can read any of its pull subscriptions.

---

## 5. Request feature codes

Replace `webhook.call` with a typed function, `integration.request`, that fits the function registry from `FEATURE_PARITY_PLAN.md` 2.3.

| Param | Type | Meaning |
|---|---|---|
| `connector` | connector picker | Where to send it |
| `path` | text | Appended to the connector URL, templated |
| `request_key` | text | Free label the receiver switches on: `room_status`, `minibar`, `door_open` |
| `collect` | list of `{name, prompt, min, max, terminator}` | Optional digits to collect before sending (e.g. item code, then quantity) |
| `mode` | enum | `fire_and_forget` (queue it, play confirmation now, retry in background) · `wait` (wait for the answer, up to `timeout_ms`, max 8 s) |
| `on_success` / `on_failure` | prompt or TTS text | What the caller hears when the receiver doesn't say otherwise |

**Request body** (CallSign envelope, type `feature_code.request`):

```json
{
  "request_key": "minibar",
  "code": "*22",
  "dialed": "*2214502",
  "captures": { "1": "145", "2": "02" },
  "collected": { "item": "145", "quantity": "2" },
  "caller": { "extension": "2104", "name": "Room 2104", "tags": ["room"], "endpoint": "device:00:15:65:aa:bb:cc" },
  "call_id": "8c3e…"
}
```

**Response** (only read in `wait` mode; anything non-JSON or non-2xx uses `on_failure`):

```json
{ "action": "play", "prompt": "ivr/ivr-thank_you.wav" }
{ "action": "say", "text": "Two items added to room 2104." }   // TTS module
{ "action": "transfer", "destination": { "type": "extension", "target": "100" } }
{ "action": "hangup" }
```

`transfer` destinations go through the destination registry (`FEATURE_PARITY_PLAN.md` 2.4), so a receiver can only send the caller where the tenant could.

`fire_and_forget` codes go through the event outbox (section 4.5), so a PMS that is briefly down still gets the maid-status change. The old `webhook.call` codes migrate to `integration.request` with a connector created from their URL (auth none, signing on), flagged for review if the URL fails the egress check.

**Examples (all just codes a tenant configures; none are seeded):**

| Code | `request_key` | Collect | Mode |
|---|---|---|---|
| `*21` + status digit | `room_status` | — (capture) | fire_and_forget |
| `*22` | `minibar` | item (3), quantity (2) | wait → "say" total |
| `*23` | `housekeeping_request` | — | fire_and_forget |

---

## 6. Call requests (originate)

`POST /v1/calls` (scope `calls:originate`):

```json
{
  "from": { "type": "extension", "target": "100" },          // rings first
  "to":   { "type": "extension", "target": "2104" },         // connected after "from" answers
  "caller_id": { "name": "Front Desk" },
  "auto_answer": false,
  "timeout_s": 30,
  "on_answer": null                                           // or {"play": "…"} / {"say": "…"} for notification calls with no "to"
}
```

- Returns `202` with `call_id`; progress arrives as normal `call.*` events.
- `to` may be external only if the key's constraints allow it (`allow_external`), and outbound routing / toll restrictions of the `from` extension still apply.
- Implemented with ESL `originate` + `bridge`, via the existing tenant-scoped device-dial code, with the `callsign_call_id` variable set so events correlate.
- Also powers the portal's click-to-call (parity gap in the UC table).

---

## 7. Scheduled calls (wake-up as one use)

### 7.1 Model and worker

```go
type ScheduledCall struct {
    ID, TenantID
    ExtensionID  uint
    Purpose      string     // "wakeup", "reminder", "check_in"
    At           time.Time  // stored UTC; created from local time + tenant/extension TZ
    Recurrence   string     // "" | RRULE ("FREQ=DAILY;COUNT=3")
    Prompt       PromptRef  // recording id | TTS text | default
    Confirm      bool       // "press 1 to confirm, 2 to snooze"
    SnoozeMin    int        // default 9
    Retries      int        // default 2
    RetryMin     int        // default 5
    EscalateTo   *Destination // after final failure (front desk); optional
    Source       string     // api | feature_code | portal
    State        string     // pending | in_progress | done | failed | cancelled
    Attempts     int
    Outcome      string     // confirmed | answered | snoozed | no_answer | busy | cancelled
    ExternalRef  string     // the PMS's own id, echoed in events
}
```

- A worker in the API (not FreeSWITCH `sched_api`) claims due rows with `SELECT … FOR UPDATE SKIP LOCKED`, so schedules survive FreeSWITCH and API restarts and run once with several API nodes.
- The call is an `originate` to the extension that parks the answered leg into a small ESL routine: play prompt, collect 1 / 2, record the outcome.
- Every terminal outcome raises `schedule.call_completed` or `schedule.call_failed`; creation and cancellation raise `schedule.created` / `schedule.cancelled`, so the PMS sees wake-ups the guest set from the phone.
- Respects DND? Configurable per purpose (wake-ups ignore DND by default).

### 7.2 Entry points

- **API:** `POST/GET/DELETE /v1/extensions/{ext}/scheduled-calls` (scope `schedules:write`).
- **Portal:** user page "Wake-up / reminder calls"; admin page replaces `WakeUpCalls.vue`.
- **Feature code (optional):** typed function `schedule.wakeup` (FusionPBX uses `*925`): prompts for HHMM, reads it back, 1 = confirm, 2 = re-enter, 3 = cancel existing. Gated by a new `scheduled_calls` module.

---

## 8. Extension, voicemail and "occupancy" endpoints

### 8.1 Rename

`PATCH /v1/extensions/{ext}` with scope `extensions:rename` accepts only:

```json
{ "display_name": "Smith, John", "caller_id_name": "Room 2104" }
```

Applies to directory name, internal caller ID name and (optionally) device display labels; flushes the FreeSWITCH directory cache for that user (the same flush used by device-line changes) and re-provisions affected devices on their next check-in. Raises `extension.updated`.

### 8.2 Voicemail

| Endpoint | Scope | Effect |
|---|---|---|
| `GET /v1/voicemail/{mailbox}` | `voicemail:read` | Counts, greeting set, PIN set (bool), last message time |
| `DELETE /v1/voicemail/{mailbox}/messages` | `voicemail:manage` | Delete all messages (files + rows), MWI off |
| `PUT /v1/voicemail/{mailbox}/pin` | `voicemail:manage` | `{"pin":"4821"}` or `{"generate":true}` → returns the generated PIN once. Validated against the tenant's PIN policy (length, no repeats/sequences) |
| `DELETE /v1/voicemail/{mailbox}/greeting` | `voicemail:manage` | Back to default greeting |

### 8.3 Reset action (e.g. a hotel check-out, a hot-desk handover)

`POST /v1/extensions/{ext}/reset` (needs every scope the selected options touch):

```json
{
  "clear_voicemail": true,
  "reset_greeting": true,
  "pin": { "generate": false, "value": null, "clear": true },
  "clear_forward": true,
  "clear_dnd": true,
  "cancel_scheduled_calls": true,
  "display_name": "Room 2104",
  "class_of_service": "internal_only"
}
```

One call, one transaction where possible, one `extension.reset` event listing what changed. Check-in is the same call with different options (guest name, `class_of_service: "local"`). Class of service needs named outbound restriction profiles (toll_allow sets), which is also a parity gap.

### 8.4 Voicemail without a PIN from the extension's own phone

**Setting** (mailbox level, inherited through the settings layer: system → plan → tenant → extension):

`voicemail.pin_from_own_endpoint`: `required` (default) · `skip`

The feature-code param `pin = skip_own` stays and means "allow skipping"; skip happens only if both the code and the mailbox allow it. A tenant can set `skip` on any extension, or on every extension with a given tag through the settings layer. A hotel might set it for its room phones so guests press `*97` and hear their messages.

**What "own phone" means** — decided by SIP authentication, never by caller ID number:

1. The call was authenticated as the extension itself (`variable_user_name` / `sip_auth_username` == extension, in the extension's domain), **or**
2. it was authenticated as a device (`d_<mac>`) and that device's **first line** is this extension (a shared reception phone with many lines doesn't unlock all of them; a per-line `voicemail_trusted` flag can widen this), **or**
3. it came from an app registration (`ClientRegistration`) of this extension.

Calls from trunks, IVR transfers, `*98`-style "ask which mailbox" or anything without one of these identities always need the PIN. Built (2026-12-21): the feature-code and voicemail modules resolve the identity from the channel's `sip_auth_username` / `sip_auth_realm` with `models.AuthenticatedExtension`. This replaced the old `mailbox == Caller-Caller-Id-Number` check. The mailbox-level setting above was built on 2026-12-24 (step 8).

---

## 9. No vertical presets: capabilities are configured one by one

CallSign ships **no hotel (or other vertical) mode, template or preset**. Every capability in sections 2–8 is switched on and configured on its own, per tenant, because two hotels — let alone a hotel, a clinic and a hostel chain — won't want the same mix:

- each is a module or setting that resolves through the normal inheritance (system → plan → tenant → extension), so a plan can allow it and a tenant can turn it on, off or tune it;
- none depends on another unless it technically has to (request feature codes need a connector; `cdr.created` needs CDR);
- nothing is named after a vertical in code, data or the UI. Words like "room" exist only as tags or labels a tenant chooses.

How a hotel *could* combine them is written up as a guide, not built in: `docs/guides/HOSPITALITY.md`. Other uses (clinics, senior living, campuses, CRM integration) get their own guides the same way.

**Removing the old hospitality code:** `HotelRoom`, its handlers and routes, `Hospitality.vue`, `WakeUpCalls.vue`'s `sched_api` path and the hospitality flags on `TenantForm` / `TenantProfile` are deleted once the generic pieces they overlap exist. A one-time migration copies any existing `HotelRoom.GuestName` to the linked extension's display name and adds the tag `room` to linked extensions, so existing data isn't lost; no hospitality behaviour depends on that tag.
> **Done (2026-12-24, step 9).** The model, handlers, routes, page, tenant setting and unused `ENABLE_HOSPITALITY` flag are gone. The run-once migration `legacy_rooms_to_tags_v1` does the copy above (a room linked by id or by number, in its own tenant; deleted rooms skipped). The old `hotel_rooms` table is left in place, unused, to drop by hand. The *Wake Up Calls* nav entry is now *Scheduled Calls*. `docs/guides/HOSPITALITY.md` is rewritten against the built API.

**PMS protocols:** many property-management systems speak FIAS (Oracle Opera) or older serial/TCP PBX protocols rather than REST. Those don't go in the core. A separate **bridge** process (own repo/container) translates such a protocol to the v1 API and the event webhooks. The generic API is the contract; bridges are adapters, optional per customer.

## 10. Order of work

Each step is useful on its own and has its own tests.

1. ✔ **Security fixes in what exists (small, do first):**
   - Egress guard for `webhook.call` (section 3 rules), shared by everything later.
   - Voicemail "own" by SIP auth identity, not caller ID (8.4).

   > **Status (2026-12-21): done, unit-tested, not yet checked live.**
   > - **Egress guard:** `api/utils/egress` is used by every request to a tenant-set URL:
   >   - the webhook feature code;
   >   - both contact-sync handlers;
   >   - holiday ICS import;
   >   - the IVR flow's web-request and REST nodes;
   >   - fax webhooks.
   >
   >   What it blocks:
   >   - Loopback, private, link-local, CGNAT, multicast and reserved addresses, including IPv4-mapped, NAT64 and 6to4 forms.
   >   - It checks the address actually dialled (after DNS) and every redirect (at most 3), and ignores proxy environment variables.
   >   - `EGRESS_ALLOWED_CIDRS` allows specific private ranges.
   >   - Webhook codes are also checked on save. Existing codes with a blocked URL now play the error tone.
   > - **Voicemail owner:** `models.AuthenticatedExtension` resolves the SIP digest user (`sip_auth_username`, realm must match the domain) to the extension it signed in as:
   >   - the extension itself, or its number alias;
   >   - a device whose *first* line is that extension;
   >   - an app of that extension, while softphones are allowed.
   >
   >   What changed:
   >   - `*97` "own mailbox" and the PIN skip use it, not caller ID.
   >   - A call with no signed-in identity is asked for a mailbox and PIN.
   >   - The mailbox-level `pin_from_own_endpoint` setting: built 2026-12-24 (step 8).
   > - **The same fix for the other feature codes (done):** call forward, DND, recording on/off, queue agent login/logout, group pickup and "own conference room" now act on the signed-in extension (`lookupCallerExtension` in `featurecodes/user_features.go`). A call with no signed-in identity hears "not authorised".
   >   - Caller ID is kept only as a label, in park records and logs.
   >   - Webhook and custom dialplan templates gain `${extension}`, the signed-in extension, which receivers can trust; Lua gets `fc_extension`. `${caller_id}` is unchanged.
2. **API keys + v1 skeleton:** model, hashing, `RequireAuth` fallback, scopes, constraints, audit, rate limit, key management UI, OpenAPI. First endpoints: `extensions` read/rename, voicemail clear/PIN/reset, `cdr` read.
   - **Partly done (2026-12-23, with fax F3d):** tenant keys, hashing, scopes, the fax box constraint, allowed addresses, expiry, revoke, audit, rate limit, `Idempotency-Key`, RFC 7807 errors, the key management page and an OpenAPI description. Keys authenticate only `/api/v1` (a separate `RequireAPIKey`), not the portal's routes, since those check user roles. The first endpoints are `/v1/faxes` and `/v1/fax-boxes`. Still to do: system keys, and more constraint types. The extension and voicemail endpoints above came with step 8 (2026-12-24); `cdr` read is still to do.
3. **Connectors + outbox + event subscriptions** with `call.ended`, `cdr.created`, `voicemail.received`; delivery log UI; test-send. Add `CHANNEL_HOLD/UNHOLD`, `call_id` propagation, then the rest of `call.*`.
   - **Partly done (2026-12-23, with messaging M2a):** HTTP connectors (sign-in, signing secret with rotation, timeout), event subscriptions (types or families, path, `numbers` filter, health and auto-disable), the outbox and delivery worker (signing, retries to 24 h, dead letters, per-key ordering, redeliver, 14-day log), the test send and the Tenant Settings → Integrations page. Events: `message.*`, then `cdr.created` and `voicemail.received` (2026-12-23, see step 4). Still to do: `call.ended` and the rest of `call.*`; connector headers and methods other than POST.
   - **Live call events (2026-12-25): built.** `call.started`, `call.ringing`, `call.answered`, `call.held`, `call.resumed` and `call.ended`, raised from FreeSWITCH's channel events (`CHANNEL_CREATE`, `PROGRESS[_MEDIA]`, `ANSWER`, `HOLD`/`UNHOLD` (now subscribed), `HANGUP_COMPLETE`) by a tracker in `services/esl/callevents.go`, off the shared event loop.
     - **One call, one id:** every leg carries the first leg's id as `Channel-Call-UUID`, which is the `call_id`. It equals the `uuid` of the call's `cdr.created` record and of `POST /v1/calls`. Events are ordered per call (`sequence`). The call ends when its last leg does.
     - **Every event** carries `call_id`, `direction` (internal, outbound or inbound: the dialplan's `call_direction` when set, else worked out from whether caller and callee are the tenant's extensions), `from`, `from_name`, `to`, `extension` (the tenant's extension the call is about: the caller's, or for inbound calls the dialled one) and `did` (the number dialled, inbound). A phone or app signed in as an extension is reported as that extension, named by its caller ID name, not its login.
     - **Per event:** `call.ringing` has `ringing_extension` (or `ringing_number` for an outside leg), once per leg; `call.answered` has `answered_by` (`extension` with `answered_extension`, `external` with `answered_number`, or `system` when the phone system answered first: voicemail, an IVR, a queue), raised again for each further extension that answers (an IVR, then a person); `call.held`/`call.resumed` have `held_by`; `call.ended` has `hangup_cause`, `duration`, `billsec` and `disposition` (as `cdr.created`'s `outcome`).
     - **The tenant can be known late:** a call placed through a transfer or an originate only gets its domain when the dialplan runs, sometimes after the extension starts ringing. Its events wait until then and are raised in order; a call whose tenant never becomes known raises nothing.
     - **Integrations page:** a "Live calls" group; the outside-calls-only option applies to it, as to call records.
     - **Tested** with unit tests (an internal call with hold, a late tenant, voicemail answering, an inbound call the caller gives up on, an unknown domain) and live on the FreeSWITCH stack with a stand-in receiver: a call ringing the browser softphone, answered, held and resumed, and a call voicemail answered, each arrived in order, with ids matching their call records; the outside-calls-only subscription got neither.
     - **`call.transferred` (2026-12-25):** a phone that transfers its call (a SIP REFER, as the browser softphone's Transfer button sends) leaves with `transfer_destination` set; the event has `transferred_by` (its extension), `transfer_to` (the number or extension) and `transfer_type` (`blind`). The call keeps its `call_id`; the target ringing and answering are its next events. FreeSWITCH sometimes moves that leg to a call id of its own just before it hangs up, so each leg stays in the call it was first seen in. Checked live with the softphone, both ways round.
     - **Attended transfers (2026-12-25):** a phone that speaks to someone on a second call and then joins the two (a REFER with Replaces). The first call keeps its `call_id` and takes over the second call's remaining legs; `call.transferred` has `transfer_type` `attended`, `transfer_to` (who was on the second call) and `consult_call_id` (the second call's `call_id`). The second call gets its own `call.ended`, before or after that event. Checked live with SIP test phones: the transferrer called, placed both calls, and consulted the phone system. The same check found that holds and transfers by whoever placed a call were credited to the person they called; fixed.
     - **Codes pressed during a call, and the API (2026-12-25):** `*1` and `*2` (`FEATURE_PARITY_PLAN.md` section 7, step 3) and `POST /api/devices/:mac/transfer` raise the same event, blind or attended. For `*2`, asking someone is a call of its own with its own `call_id`; the event doesn't name it (no `consult_call_id`), and going back to the first call raises no transfer.
     - **Queues:** the agent's side of a queue call is a call of its own (`from` the caller, `extension` the agent), so its transfer is reported under that `call_id`, and the caller carries on under theirs.
     - **Not yet:** an outbound call through a carrier checked live (the test stack has none; the unit tests cover the outside leg's fields).
4. **CDR billing fields** (`billsec`, hold, account code, classification on outbound routes).
   - **Done (2026-12-23, with `cdr.created` and `voicemail.received` from step 3):**
     - **Fields:** `hold_seconds` (FreeSWITCH's `hold_accum_seconds` of the call's first leg), `account_code` (`accountcode`, from the extension, now editable on the extension's Billing card and through the API, or from the number), `outbound_route` and `call_class`. Both the XML dialplan's routes and call control set `callsign_route`, `callsign_gateway` and `callsign_route_class` before bridging.
     - **Classes:** internal (between extensions), inbound, emergency, toll-free (North American 8xx, for tenants there), a route's own class (premium, say), else domestic or international by the number and the tenant's country, as the call class guard decides. System routes serve every country, so a route's local/domestic/international label doesn't decide it. Routes have no separate classification field: their call class is reused.
     - **`cdr.created`** is raised once the record is stored: the 4.4 shape, with `call_class` for `classification`, `outcome` (answered, busy, no_answer, cancelled, failed) for `disposition`, plus `queue` and `recorded`; no `extension_tags` or `recording_url` yet. Subscriptions can take **outside calls only** (`external_calls_only`), which leaves out calls between extensions.
     - **`voicemail.received`**: mailbox, its name, caller, length, recording time, the call, `forwarded_from` for a forwarded copy, and `audio_url`, `/api/v1/voicemails/{id}/audio` (absolute with `PUBLIC_URL`), which needs an API key with the new `voicemail:read` scope; 410 once the recording is gone (deleted, or emailed and deleted). No transcript yet.
     - **Integrations page:** events are grouped by family (texts, call records, voicemail), each with "all of them" or single events, and the outside-calls option shows with call record events. The number filter applies to text events only.
     - **Not yet:** ~~`call.ended` and the rest of `call.*`~~ (built 2026-12-25, see step 3), hold time on the answering side of an inbound call (the second leg's CDR isn't posted), caller-entered account codes.
     - **Tested live** on the FreeSWITCH stack, with a stand-in receiver: an internal call held 5 s reported `hold_seconds: 5`; calls from extension 1001 carried its account code; `+18005551212` was toll-free, `+442071234567` international and `+12125550199` domestic; every event arrived signed, internal calls went only to the all-calls subscription and outside calls to both. The audio endpoint returned a stored 100 KB recording with a `voicemail:read` key and refused a key without it. Setting and clearing the account code through the API changed the next call's record. A voicemail couldn't be left live (the stack's looped test line records no audio), so `voicemail.received` is covered by unit tests.
5. **`integration.request` feature codes** (replaces `webhook.call`), fire-and-forget first, `wait` mode + response actions second.
   > **Built (2026-12-23).** A code sends a signed `feature_code.request` (request key, code, dialled digits, captures, up to three collected digit entries, the signed-in extension, caller ID, call ID) to one of the tenant's connectors, at an optional templated path. Fire-and-forget queues it as a direct delivery: retried with backoff, held while the connector is off, ended if it is deleted, and shown in the delivery log (`connector_id` filter). Wait sends it now with a 500–8000 ms timeout, then plays, says (500 characters at most), transfers (only to a destination the tenant could pick) or hangs up as the answer asks; anything else plays the code's failure text or tone. The connector must be the tenant's own on save, and a connector codes send to can't be deleted. `webhook.call` is kept for codes that already use it but no longer offered: moving them would change GET to a signed POST and break their receivers.
6. **Scheduled calls** worker + API + portal, then the `schedule.wakeup` feature code; remove `sched_api` wake-ups.
   > **Built (2026-12-24).** The existing `WakeupCall` grew into the scheduled call of §7.1 (purpose, prompt, confirm, snooze, retries, DND, outcome, source, external ref) instead of a new table. The worker claims a due call, rings `user/<ext>` (the phone itself, not its forwarding) with the answered leg sent back to the feature code module, which plays the message and reads 1 (confirm) or 2 (snooze, at most 3 times). Unanswered, busy or unconfirmed tries are retried; a try with no report within 5 minutes counts as lost; a call more than 30 minutes late is missed rather than rung. Several rooms ring at once. Events: `schedule.created`, `schedule.cancelled`, `schedule.call_completed` (confirmed, answered, snoozed) and `schedule.call_failed`. Public API with `schedules:read` / `schedules:write`, the admin page, and `*925` (enter HHMM, hear it read back, 1 to set; dialled again: keep, change or cancel), gated by the new `scheduled_calls` module (calls already set keep ringing). New tenants get `*925`; existing ones turn on the Wake-up Calls group under Feature Codes. DND (open question below): ignored unless the call asks to respect it. Not built yet: escalation after the last failed try (`EscalateTo`), RRULE recurrence beyond once/daily/weekdays, and a page in the user portal.
7. **`POST /v1/calls`** originate + portal click-to-call.
   > **Built (2026-12-24).** `POST /v1/calls` (scope `calls:originate`) rings `from`, one of the tenant's extensions. Once it answers, the call goes to `to` (an extension, or a number if the key's `originate.allow_external` is set) through the tenant's dialplan, so outbound routes and the extension's call permissions apply. With no `to`, `on_answer` plays one of the tenant's sounds or says up to 500 characters, twice. Options: `caller_id.name`, `auto_answer` (intercom headers), `timeout_s` 5–120. It answers 202 with a `call_id`, which is also the first leg's channel UUID and its call record's `uuid`. `GET /v1/calls/{id}` shows ringing → answered → ended, or failed with the hangup cause, for the key's own calls only. The call record closes the request. A key has at most `originate.max_concurrent` calls under way (default 4, up to 50), set in the key editor. The portal's dial endpoint uses the same code: a plain user always rings their own extension. Call history and contacts have "Ring my desk phone, then connect" next to the browser call button, and the contact call and message buttons that did nothing now work. Not built yet: `call.*` progress events (poll the call, or use `cdr.created`), and a `from` other than an extension.
8. **Extension tags, reset action, class-of-service profiles, mailbox-level PIN setting** (the last needs settings inheritance, parity step 5).
   > **Built (2026-12-24).**
   > - **Tags:** extensions carry up to 10 lowercase tags, set on the extension page and shown and filtered on the extension list (`?tag=` too). An API key can be limited to extensions with some tags (`constraints.extensions.tags`, set in the key editor). The v1 extension, voicemail, scheduled-call and call endpoints then answer 403 `out_of_scope` for any other extension, and lists leave them out.
   > - **Classes of service:** named per-tenant sets of the calls allowed (`toll_allow`: every call, national plus chosen classes such as international or a route's own class, or internal and emergency only), on a new Classes of Service page. An extension that points at one gets its `toll_allow` from it, over its profile and its own setting; the directory, call control and fax sending all use it. One in use can't be deleted, and editing one flushes the tenant's directory.
   > - **v1 endpoints:** `GET /v1/extensions[/{ext}]` (`extensions:read`), `PATCH /v1/extensions/{ext}` (`extensions:rename`: directory and caller ID name, raises `extension.updated`), and §8.2's voicemail status, delete all messages, PIN (`pin`, `generate`, `clear`; weak PINs refused; a generated one is returned once) and greeting reset (`voicemail:manage`). New scopes `extensions:state` and `voicemail:manage`.
   > - **Reset:** `POST /v1/extensions/{ext}/reset` does §8.3's options and needs every scope they touch. Everything that can be refused (scopes, class key, names, mailbox) is checked before anything changes; the steps then run one after another, not in one database transaction, because deleting voicemail files can't be rolled back. It answers with what changed, and raises one `extension.reset` (no PIN in it).
   > - **PIN from the mailbox's own phone:** the `voicemail.pin_from_own_endpoint` setting (Always ask / Skip), inherited system → plan → tenant → mailbox and shown with the mailbox's settings. The PIN is skipped only when both the feature code (`skip_own`) and the mailbox allow it. So existing `skip_own` codes keep working, a run-once migration sets the setting to Skip for each tenant (or the system) that had one.
   > - Not built yet: settings by tag (§8.4's "every extension with a given tag"), `extensions:write`, number-range and id key limits, registration state in the v1 extension.
9. **Remove the old hospitality code** (section 9): migrate `HotelRoom` data, delete the model, handlers and views. Write `docs/guides/HOSPITALITY.md` against the shipped API.
   > **Done (2026-12-24).** See section 9.
10. **Polling and streaming event endpoints**, then a reference FIAS bridge if a customer needs one.
   > **Polling and streaming built (2026-12-24)**, see §4.5. The bridge waits for a customer who needs it.

## 11. Open questions

- Should system-level subscriptions (an MSP billing all tenants' calls) be allowed, and do tenants see them? Proposed: yes, visible read-only to the tenant admin as "Your provider receives: cdr.created".
- Recording and voicemail audio in events: signed URLs (proposed, 24 h expiry) or pushed files? Pushing large files through webhooks is a poor fit.
- Do API keys belong to a user (and die with them) or to the tenant? Proposed: tenant, with `created_by` for audit.
- Scheduled calls during DND, and escalation after the final failed attempt: should these be settings per schedule `purpose`, or per scheduled call only? (Proposed: per call, with tenant-level defaults per purpose.)
