# CallSign Backend TODO — 2026-06-25

> **Purpose:** Audit findings from review of `/api/` (Go backend). Documents endpoints that return stubs, features that are half-implemented, ESL commands that are misimplemented, and wiring gaps.
>
> **Last Audit:** 2026-06-25  
> **Scope:** `api/handlers/`, `api/services/`, `api/middleware/`, `api/router/`  
> **Related:** `docs/FEATURE_PARITY_PLAN.md` (current status; `docs/old/GAP_STATUS_2026-04.md` is the old gap list), `ROADMAP.md`

---

## Severity Legend

| Symbol | Meaning |
|--------|---------|
| 🔴 | Critical — endpoint returns "Not Implemented" / 501 or feature is functionally broken |
| 🟠 | High — misimplemented or partially broken; will fail under normal use |
| 🟡 | Medium — wiring/logic gap; works in happy path but has hidden assumptions or fake data |
| 🔵 | Low — TODO/code hygiene; cosmetic or minor |

---

## 🔴 Critical — Empty Stubs

### Bridges CRUD (5 endpoints)
- **File:** `api/handlers/system_handlers.go:625-643`
- **Functions:** `ListBridges`, `CreateBridge`, `GetBridge`, `UpdateBridge`, `DeleteBridge`
- **Issue:** All 5 handlers return `{"error":"Not implemented"}` or empty array. The `Bridge` model exists but is unwired.
- **Fix:** Implement standard GORM CRUD pattern matching other admin resources. Add Bridge model to `api/models/`.

### System Settings (read-only)
- **File:** `api/handlers/system_handlers.go:1130-1132`
- **Function:** `UpdateSystemSettings`
- **Issue:** Returns 501. Settings are exposed via GET only.
- **Fix:** Persist dynamic settings to a `system_settings` table; or remove route if not needed.

### System Logs
- **File:** `api/handlers/system_handlers.go:1134-1136`
- **Function:** `GetSystemLogs`
- **Issue:** Returns `{"data":[], "message":"Not implemented"}`.
- **Fix:** Query `audit_logs` table (or Loki if enabled) with filtering by level/date/tenant.

### IVR Database Node — MySQL & Default backends
- **File:** `api/services/esl/modules/ivr/service.go:835-845`
- **Functions:** `executeMySQLQuery`, `executeDefaultQuery`
- **Issue:** Both log a warning and return error. Only REST backend is implemented for IVR "Database" nodes.
- **Fix:** Either implement MySQL/Postgres connections using `database/sql`, OR remove those options from the flow node UI.

### Password Reset
- **File:** `api/handlers/handlers.go:627-672`
- **Function:** `RequestPasswordReset`
- **Issue:** TODO at lines 658, 666. Token never persisted, no email sent. Token returned in response body (security leak in production).
- **Fix:** Create `password_reset_tokens` table (token, user_id, expires_at, used_at); generate token, store, send via email service.

---

## 🟠 High — Misimplemented / Broken

### 1. Device Reboot & Reprovision — Invalid ESL commands
- **File:** `api/handlers/device_handlers.go:557-615`
- **Functions:** `ReprovisionDevice`, `RebootDevice`
- **Issue:** Uses `sofia profile internal flush_inbound_reg <user@domain> reboot` — not a valid FreeSWITCH command. Also panics on devices with no lines (`device.Lines[0]` access without bounds check). No error handling on the `API()` call.
- **Fix:** Replace with proper SIP NOTIFY (`sofia profile internal send_notify <user> reboot`) OR use the device's provisioning URL endpoint to trigger a re-fetch. Add bounds check for `device.Lines`.

### 2. Dead WebSocket Route — `/api/ws`
- **File:** `api/handlers/handlers.go:201-247` (route registered at `api/router/router.go:842`)
- **Function:** `HandleWebSocket`
- **Issue:** Token is verified but client is **never registered** with `r.WSHub`. Variables `clientID` and `tenantID` are computed then discarded (`_ = clientID; _ = tenantID`). Endpoint only runs a keepalive loop. Real-time events flow through `/api/ws/notifications` instead.
- **Fix:** Either remove the `/api/ws` route (preferred — `/api/ws/notifications` is the canonical endpoint), or wire it to the hub by calling `h.WSHub.Register(...)` and bridging the read loop to the hub's broadcast mechanism.

### 3. FreeSWITCH Live Endpoints — Unparsed Text
- **File:** `api/handlers/live_handlers.go:100-112`, `:230-246`
- **Functions:** `GetActiveCallsData`, `GetDeviceRegistrations`
- **Issue:** Both call `h.ESLManager.Client.API(...)` and return `fiber.Map{"raw": result}`. Frontend receives a raw text blob, not structured JSON.
- **Fix:** For `GetActiveCallsData`, use the `show channels as json` output (it IS JSON) and unmarshal into a typed struct. For `GetDeviceRegistrations`, parse `sofia status profile internal reg` output (line-by-line) into a typed list.

### 4. Live Queue Stats — Wrong ESL Commands
- **File:** `api/handlers/live_handlers.go:141-158`
- **Function:** `GetLiveQueueStats`
- **Issue:** Uses `callcenter_config tier list agents <queue>` (counts tiers, not members). `countOutputLines` (lines 249-260) subtracts 1 from newline count to "remove header" — fragile and wrong when output has no header.
- **Fix:** Use `callcenter_config queue list members <queue>` for member counts. Parse output line-by-line and match on member ID prefix rather than counting newlines.

### 5. Live Recording — Panic Risk
- **File:** `api/handlers/live_handlers.go:37-39`
- **Function:** `StartCallRecording`
- **Issue:** `filename := fmt.Sprintf("call_%s_%s.wav", req.UUID[:8], timestamp)` — slices without length check. Will panic if UUID < 8 chars.
- **Fix:** Add `if len(req.UUID) < 8 { ... return 400 }` guard before the slice.

### 6. ESL Manager Port Hardcoded
- **File:** `api/services/esl/manager.go:67`
- **Issue:** `8021, // TODO: make configurable`. Cannot connect to FreeSWITCH on a non-default port without code change.
- **Fix:** Read from `cfg.FreeSwitchESLPort` (or new env var), default to 8021.

### 7. Ring Group Missed Calls — Half-Implemented
- **File:** `api/services/esl/modules/callcontrol/service.go:339-344`
- **Function:** `handleRingGroup` (missed-call branch)
- **Issue:** Fires `fireRingGroupEvent(..., "missed")` (in-memory) but does not persist a missed call record and does not send email when `rg.MissedCallEmail != ""`. TODO at line 343.
- **Fix:** After firing the event, INSERT into a `missed_calls` table (or `call_records` with disposition=missed) and call `m.emailService.Send(...)` when `rg.MissedCallEmail` is set.

### 8. Fax Email/Webhook Notifications — Never Fired
- **File:** `api/services/fax/manager.go:1054-1076`
- **Function:** `sendNotifications`
- **Issue:** Creates `FaxNotificationLog` rows with `status: "pending"` but never actually sends. TODO at lines 1063 and 1075. Log rows will sit "pending" forever.
- **Fix:** After creating log rows, call `m.emailService.Send(...)` for email type, and `http.Post(box.NotifyWebhook, ...)` for webhook type. Update log status to "sent" or "failed".

### 9. SystemNumber Destinations — Hardcoded Context
- **File:** `api/handlers/system_handlers.go:2237, 2347`
- **Functions:** `CreateSystemNumber`, `AssignNumberToTenant`
- **Issue:** All auto-created `Destination` records use `Context: "public"`. No per-tenant context selection. If a tenant uses non-default contexts, numbers will route incorrectly.
- **Fix:** Read `tenant.Settings` for a configured `destination_context` field, default to `public`. Allow override in the request body.

---

## 🟡 Medium — Wiring / Logic Gaps

### 10. GetExtensionContacts — Wrong Scope
- **File:** `api/handlers/extension_portal_handlers.go:328-343`
- **Issue:** Filter is `tenant_id = ?` only. Returns ALL tenant contacts, not the calling extension's personal contacts.
- **Fix:** If `Contact` model has `extension_id`, scope on it. Otherwise document as "tenant-shared" and update UI label.

### 11. CreateExtensionContact — Discards Extension Context
- **File:** `api/handlers/extension_portal_handlers.go:345-368`
- **Issue:** Sets `contact.TenantID = tenantID` but `_ = ext` (resolved then discarded). Comment says "Associate the contact with the extension if the model supports it" — it does not currently.
- **Fix:** Add `extension_id` column to `Contact` model; set it from the resolved extension on creation.

### 12. GetSystemStats — Fake Online Device Counts
- **File:** `api/handlers/system_handlers.go:1243-1251`
- **Issue:** `totalRegs` from Sofia is proportionally split across device types with integer division — this is fake data, not actual online counts.
- **Fix:** Don't split `totalRegs`. Return raw count plus a `by_type` breakdown if you must, but make it clear the split is a heuristic.

### 13. GetSystemStatus — Incomplete Health Check
- **File:** `api/handlers/system_handlers.go:1138-1156`
- **Issue:** Reports ESL status only. Doesn't include Redis, ClickHouse, Fax manager, TTS cache, email service health.
- **Fix:** Add `db.Ping()`, `redis.Ping()`, `chClient.IsEnabled()`, `eslManager.TTS != nil`, `eslManager.EmailService != nil` checks.

### 14. TTS Service Init Failure — Silent Degradation
- **File:** `api/main.go:151-161`
- **Issue:** On TTS init failure, logs a warning and continues. `eslManager.TTS` remains nil. IVR falls back to inline TTS (fine), but no surfaced signal.
- **Fix:** Expose TTS status via `/api/system/status` so operators can see when cache is disabled.

### 15. Email Service Init — Silent Voicemail-Email Failure
- **File:** `api/main.go:163-170`
- **Issue:** If `SMTP_HOST` not set, email service is never created. Voicemail-to-email then silently breaks.
- **Fix:** Same as #14 — surface email service status on `/api/system/status`.

### 16. Conference Service — Manager() May Be Nil
- **File:** `api/services/esl/modules/conference/service.go:366-368`
- **Issue:** All live conference ops depend on `s.Manager()` returning a non-nil manager. Verify `confService` in `main.go:105-106` is wired with the ESL manager reference. If not, all live ops return 503.
- **Fix:** Verify wiring in `main.go` — `conferencemod.New(db)` likely needs to receive the ESL manager OR set it via a setter after ESL starts. Add a startup self-check that logs a clear error if `Manager()` is nil.

---

## 🔵 Low — TODO / Code Hygiene

### 17. Gateway Model — Leftover Migration Comment
- **File:** `api/models/gateway.go:72`
- **Issue:** `// TODO: Remove after migration period`
- **Fix:** Remove the field or remove the TODO comment if no longer relevant.

### 18. ESL Port Configurable (duplicate of #6)
- See Critical item #6.

---

## ✅ Verified Working

The following were spot-checked and confirmed wired correctly:

- **Conference live control** — 12 methods (mute/deaf/kick/lock/record/floor) all call `manager.Client.API("conference <name> <action> ...")`
- **Sofia control** — `GetSofiaStatus`, `StartSofiaProfile`, `StopSofiaProfile`, `RestartSofiaProfile`, `ReloadSofiaXML` all use real `BgAPI`/`API`
- **SIP profile CRUD** — writes XML to disk via `writeSIPProfileToDisk` + `reloadSofia`
- **Gateway CRUD** — `reloadSofia` after every change
- **Live recording start/stop** — correct `uuid_record` syntax
- **Wakeup scheduling** — correct `sched_api +<delay>` syntax
- **BLF/Presence** — handlers for `PRESENCE_PROBE`, `CHANNEL_ANSWER`, `CHANNEL_HANGUP_COMPLETE` registered in `main.go`
- **Tenant provisioning** — `models.ProvisionTenant` called after tenant creation
- **CDR, Audit middleware, Fax queue, TTS cache, Messaging (Telnyx)** — wired

---

## Quick Wins (≤30 min each)

1. Implement `Bridges` CRUD with standard GORM pattern
2. Fix device reboot ESL command + add bounds check
3. Remove `/api/ws` route from `router.go:842`
4. Add length check in `StartCallRecording` (line 37)
5. Make ESL port configurable via env var

## Larger Fixes (1-4 hours)

1. Parse `show channels as json` and `sofia ... reg` outputs in live handlers
2. Implement ring group missed-call persistence + email
3. Implement fax email/webhook notification dispatch
4. Implement password reset token table + email flow
5. Implement IVR MySQL/Postgres database node

---

## Recommended Order of Attack

1. **Bridges CRUD** (unblocks the system admin UI)
2. **Password reset** (security gap)
3. **Device reboot/reprovision** (visible to operators)
4. **Live endpoint parsing** (operator panel UX)
5. **Missed call + fax notifications** (notification reliability)
6. **System status completeness** (observability)
7. **ESL port config** (deployment flexibility)

---

**Reviewers:** @shaun  
**Status:** DRAFT — items pending acceptance/triage  
**Next Review:** After Phase 1 fixes (est. 1 week)

---
