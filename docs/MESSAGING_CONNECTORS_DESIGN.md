# Messaging connectors: provider-neutral SMS/MMS at system and tenant level — 2026-12-21

**Status:** steps 1–3 and 6 of section 6 are built (2026-12-23; notes in `FAX_AND_MESSAGING_REVIEW.md` §7, M1, M2b and M3b). The webhook URLs are `/api/webhooks/messaging/{uuid}/inbound|status`, not `/api/v1/…`, which requires an API key. Section 3.6 lists where the built HTTP connector differs from section 3. The rest is design.
**Related:** `docs/INTEGRATIONS_DESIGN.md` (API keys, connectors, event delivery, egress rules).

## 0. Summary

CallSign stops being "Telnyx plus stubs". A message moves between three parties:

```
 carrier / aggregator  ⇄  [messaging connector]  ⇄  CallSign  ⇄  tenant inbox (portal, apps)
                                                       ⇅
                                          tenant's own systems (API + events)
```

1. **Messaging connectors** talk to the carrier side. There are two kinds:
   - **Built-in adapters** for carriers whose API we implement: Telnyx and a Twilio-compatible adapter (built, M3c), then Bandwidth and others when needed.
   - **CallSign Generic HTTP**, the "custom connector". CallSign POSTs outbound messages in *its own* JSON format to an endpoint you configure. Inbound messages and delivery receipts are POSTed back to a per-connector CallSign URL in the same format. Anything can sit on the other side: an aggregator, a small shim in front of a carrier CallSign doesn't support, or a tenant's own messaging gateway.
2. Connectors exist at **system level**, for a common upstream provider shared by many tenants, or at **tenant level**, for a tenant that brings its own carrier account or gateway. Each number resolves to exactly one connector.
3. Tenants' own systems integrate through the **public API**: `POST /v1/messages` to send, plus `message.*` events through the event webhooks in the integrations doc, in the same envelope. Per number, a tenant chooses where inbound goes: the CallSign inbox, their webhook, or both.

The format is our own (section 3) and kept close to Twilio/Telnyx naming, so a shim to any provider is a few dozen lines. We don't adopt a specific vendor's format as the core contract. Where a vendor format is common, such as Twilio-compatible APIs (SignalWire and several aggregators), it gets a built-in adapter instead.

## 1. What exists today

| Piece | Where | Problem |
|---|---|---|
| `SMSProvider` interface (send SMS/MMS, parse inbound/status, verify webhook) | `services/messaging/provider.go` | Good shape, keep it. Only Telnyx implements it. |
| `MessagingProvider` table with nullable `TenantID`, encrypted key and secret, `Type` enum including `custom` | `models/sms.go:124` | The manager ignores the DB credentials and uses env `TELNYX_API_KEY` for every row (`manager.go:72`). Rows of any other type are logged as unsupported. Only system admins can manage rows (`router.go:794`). |
| Inbound webhooks | `handlers/webhook_handlers.go` | Telnyx only, one global path and one global secret. Providers are found by looping ids 1–100 (`getProviders`). Inbound can't tell which connector or tenant it came from. |
| Inbound routing | `messaging.Manager.RouteInboundSMS` | Matches `Destination.destination_number` exactly, with no E.164 normalisation (inbound voice now handles `+`/`1`; SMS should share that helper). Routes into chat threads in shared or dedicated mode. Good base. |
| Outbound | `Manager.SendMessage` → queue → provider | The caller passes the provider id, instead of it being resolved from the `from` number. |
| MMS transcoding | `services/messaging/transcode.go` | Good, keep it. |

## 2. Connector model

Generalise `MessagingProvider` rather than replacing it:

```go
type MessagingProvider struct {        // "messaging connector" in the UI
    ID, UUID
    TenantID   *uint                   // nil = system connector
    SharedWith string                  // system only: all | plans | tenants | none
    SharedIDs  pq.Int64Array
    Name       string
    Type       string                  // telnyx | twilio_compat | bandwidth | callsign_http
    // credentials (encrypted), BaseURL, account fields: as today, now actually used
    // callsign_http only:
    OutboundConnectorID *uint          // an INTEGRATIONS_DESIGN Connector: URL + auth + signing + retry
    InboundSecretEnc    string         // CallSign verifies inbound POSTs with this (HMAC or bearer)
    InboundAuth         string         // "hmac" | "bearer" | "basic"
    // capabilities, rate limits: as today
    SupportsGroupMMS bool
    MaxMediaBytes    int
}
```

- **One inbound URL per connector:** `POST /api/v1/messaging/inbound/{connector_uuid}` and `POST /api/v1/messaging/status/{connector_uuid}`. The handler loads the connector by UUID, verifies the signature with *that* connector's secret, and calls that adapter's `ParseInboundWebhook`. Built-in adapters use the same paths, which replaces `/webhooks/telnyx/*`. Keep the old path as an alias for the system Telnyx connector until carriers are repointed.
- **A registry, not a switch:** `messaging.RegisterAdapter("telnyx", NewTelnyx)` builds an adapter from a DB row with decrypted credentials. `Manager.providers` is keyed by connector id and reloaded when a connector changes.
- **Tenant self-service:** tenant admins can create tenant connectors when the plan allows (`messaging.allow_byo_connector`). System connectors are created and shared by system admins.

### 2.1 Which connector a message uses

Numbers already live in `Destination` (`sms_enabled`, `sms_mode`). Add `sms_connector_id *uint`.

**Outbound**, from number F of tenant T:
1. F's `sms_connector_id`, if set.
2. Otherwise the tenant's default connector (tenant setting `messaging.default_connector`, which may point to a system connector shared with them).
3. Otherwise the system default connector.
4. Otherwise the send is rejected with `no_connector`. It is not silently queued.

**Inbound** needs no lookup by number to find the connector, because it arrives on the connector's own URL. CallSign then:
- checks that the `to` number belongs to a tenant allowed to use that connector (a tenant connector only accepts its own tenant's numbers),
- routes the message by number (shared or dedicated, as today).

A system connector shared by 200 tenants therefore needs only one carrier webhook URL.

### 2.2 Where inbound goes (per number)

`Destination.sms_delivery`:

| Value | Effect |
|---|---|
| `inbox` (default) | CallSign chat thread (shared or dedicated), as today |
| `webhook` | No thread; `message.received` event to the tenant's subscriptions only (their app owns the conversation) |
| `both` | Thread **and** event |

Events are always raised for `inbox` too, if the tenant subscribes. `webhook` only changes whether CallSign stores the conversation for its own UI.

## 3. CallSign Messaging format v1

One JSON shape is used in four places:
- outbound to a `callsign_http` connector,
- inbound from it,
- the `message.*` event `data`,
- the `POST /v1/messages` request and response.

### 3.1 Message

```json
{
  "id": "msg_01JG9…",                  // CallSign id (absent on inbound until we assign it)
  "external_id": "carrier-abc-123",     // the other side's id
  "direction": "outbound",              // inbound | outbound
  "from": "+15125550100",
  "to": ["+15125550199"],               // array: >1 = group MMS
  "text": "Your table is ready.",
  "media": [
    {
      "url": "https://pbx.example.com/api/v1/media/m_7Hk…?sig=…&exp=…",
      "content_type": "image/jpeg",
      "size": 183422,
      "filename": "menu.jpg"
    }
  ],
  "segments": 1,
  "encoding": "GSM-7",                  // GSM-7 | UCS-2 (informational)
  "tenant": { "id": 12, "domain": "grand-hotel.example.com" },   // outbound/events only
  "context": { "thread": "thr_…", "thread_id": 551, "sender_type": "extension", "extension_id": 33, "extension": "2104" },  // events only; see SHARED_INBOX_DESIGN.md §3 step 6
  "status_callback": "https://pbx.example.com/api/v1/messaging/status/2f6c…",  // outbound to connectors
  "created_at": "2026-12-21T14:03:11Z"
}
```

Rules:
- Numbers are E.164 everywhere. Short codes and alphanumeric senders are allowed in `from` when the connector says it supports them.
- `text` is UTF-8. Segment counting is CallSign's estimate; a connector may correct it in its response.
- **Media out:** CallSign sends signed, expiring URLs (24 h) to media it stores, after transcoding to the connector's `MaxMediaBytes`. A connector that can't fetch URLs can choose `media_mode: inline`, which sends base64 `data` instead of `url`.
- **Media in:** a connector may send `url` (CallSign fetches it, applying egress rules, a size cap, and a content-type allowlist of image, video, audio, vcard and pdf) or base64 `data`. CallSign stores its own copy either way, so carrier URLs expiring doesn't break history.

### 3.2 Outbound: CallSign → `callsign_http` connector

`POST {connector URL}` with the message above, signed (`CallSign-Signature`, as in the integrations doc) and with the connector's configured auth.

The response decides the next step:
- `2xx` with `{"external_id": "...", "status": "queued", "segments": 1}` is accepted.
- `4xx` is a permanent failure: the message is `failed` with the returned `{"error": {"code", "message"}}`.
- `429` / `5xx` / timeout is retried by the existing queue worker, with backoff, up to its limit.

### 3.3 Inbound: connector → CallSign

`POST /api/v1/messaging/inbound/{connector_uuid}` with `direction: "inbound"`, `external_id`, `from`, `to`, `text`, `media`, and optionally `received_at`.

Authentication is `CallSign-Signature` HMAC with the connector's inbound secret, or a bearer/basic secret when the sender can't sign.

The response is `200 {"id": "msg_…"}`. Delivery is **idempotent on `(connector, external_id)`**, so a sender may retry safely.

### 3.4 Status: connector → CallSign

`POST /api/v1/messaging/status/{connector_uuid}`:

```json
{ "external_id": "carrier-abc-123", "status": "delivered", "error": null, "at": "2026-12-21T14:03:15Z" }
```

`status` is one of `queued | sent | delivered | failed | undeliverable | read`. Each status change raises `message.status` to tenant subscriptions.

### 3.5 Tenant API

- `POST /v1/messages` (scope `messages:send`) takes `{from, to, text, media}`. `from` must be a number the key's tenant owns, and the key's constraints may limit it to some numbers. Media can be URLs or `multipart/form-data` uploads. Returns `202` with the message.
- `GET /v1/messages?number=&peer=&after=` and `GET /v1/messages/{id}` (scope `messages:read`).
- Events: `message.received`, `message.sent`, `message.status`, in the envelope from the integrations doc, with the message above as `data`.

A tenant can therefore run an external CRM or hotel guest-messaging app entirely on CallSign numbers, whichever carrier is behind them.

### 3.6 As built (M3b)

The `callsign_http` connector follows 3.1–3.4, with these differences:
- **One secret both ways.** The connector has one signing secret, made by CallSign when the connector is added and shown once (System → Messaging; "Make a new signing secret" replaces it, and the old one stops working at once). CallSign signs each send with it (`CallSign-Signature: t=<unix>,v1=<hex HMAC-SHA256 of "<t>.<body>">`). The gateway signs its inbound and status POSTs the same way (up to 5 minutes' clock difference; several `v1` values are accepted), or sends the secret as `Authorization: Bearer <secret>` if it can't sign. The connector's optional bearer token is a separate value, sent on CallSign's sends only.
- **Sends** add `Idempotency-Key: <id>`, where `id` is the same on every retry. `tenant` has only `id`; `context` isn't sent. `status_callback` is sent only when `PUBLIC_URL` is set. A 2xx without `external_id` is treated as a failure to retry, since delivery reports couldn't be matched.
- **Media** goes out as URLs only (the carrier-facing URLs CallSign already has); signed CallSign media URLs and `media_mode: inline` aren't built. Inbound media must be URLs; base64 `data` is refused with a 400 that says so.
- **Inbound** `to` may be a number or a list. A list of several (a group text) is accepted and kept one-to-one with the sender, with a note; group texting is blocked (`SHARED_INBOX_DESIGN.md` §4). `external_id` is required. The answer is `{"status":"ok"}`, `{"status":"duplicate"}` for a retry, or `{"status":"ignored"}` for a number CallSign doesn't text from, not `{"id": …}`.
- **Status** `read` is stored as `delivered`. An unknown status is a 400 that lists the valid ones.
- **Request log:** every connector, of any type, keeps its last 100 sends and webhooks (time, kind, numbers, external ID, HTTP status, outcome, duration; never message text), shown under *Requests* on the connector.

## 4. Compliance and safety

- **Opt-out keywords:**
  - `STOP`, `UNSUBSCRIBE`, `CANCEL`, `END` and `QUIT` add `(number, peer)` to `messaging_opt_outs` and block later sends with `opted_out`.
  - `START` / `UNSTOP` remove the entry. `HELP` gets an auto-reply from tenant settings.
  - Some carriers already do this, so it can be turned off per connector (`handles_opt_out: true`).
- **Rate limits** per connector (fields already exist) and per tenant (a plan limit `max_messages_day`, counted like the other limits).
- ✅ **Built (M3a, 2026-12-23):** keywords, opt-outs (`messaging_opt_outs`), replies with a one-hour cooldown per (number, person, reply), `handles_opt_out` on the connector, and plan limits per minute, day and month (`max_texts_*`). Connector rate limits are still unused. See `FAX_AND_MESSAGING_REVIEW.md`, M3a notes.
- **10DLC / campaign IDs:** a free-form `campaign_id` on the number, passed through to connectors that need it.
- **Content:** no URL shortening or rewriting. Message bodies aren't logged at info level.
- **Secrets:** encrypted, never returned, rotatable with two valid secrets during the overlap.

## 5. UI

**System → Messaging connectors:**
- Create a connector by type (the form changes with the type).
- Share it with plans or tenants, and mark a system default.
- Show its inbound and status URLs with copy buttons, and the signing secret once.
- Test send, and a log of the last 100 requests.

**Tenant Settings → Messaging:**
- Default connector, chosen from the shared system connectors and the tenant's own.
- "Add your own connector", when the plan allows it.
- Opt-out and HELP text.

**Numbers screen, per DID:**
- SMS on or off, and the connector it uses (inherited, shown as "System default: Telnyx").
- Mode (a shared inbox with its members, or a personal number with its owner: see [SHARED_INBOX_DESIGN.md](SHARED_INBOX_DESIGN.md)), and delivery (inbox, webhook or both).
- Campaign ID.

## 6. Order of work

1. **Adapter registry and DB credentials:**
   - Telnyx built from its DB row.
   - Per-connector inbound and status URLs, keeping the old Telnyx path as an alias.
   - Delete `getProviders`' loop over ids 1–100.
   - Normalise E.164 with the voice inbound helper.
2. **Outbound resolution** from the `from` number (2.1), and `Destination.sms_connector_id`.
3. ✅ **`callsign_http` adapter** (M3b, 2026-12-23; see 3.6):
   - Builds on the `Connector` from the integrations doc (that doc's step 3 comes first, or build the connector/egress code here and share it).
   - Signed media URLs and `media_mode` (not built yet).
   - Idempotent inbound.
4. **Tenant connectors**, plan flag and tenant UI.
5. **Public API** `POST/GET /v1/messages` and `message.*` events. This needs API keys (integrations doc step 2).
6. **`sms_delivery`** per number (inbox, webhook or both). **Done (2026-12-23, messaging M2b):** `inbox` or `webhook` (`both` reads as inbox, since inbox raises events too), falling back to the inbox when no integration would take the text, plus `sms_email_to` for email delivery.
7. **Opt-out handling**, then the `twilio_compat` adapter, then group MMS threads in the inbox UI.
