# FusionPBX parity: features, gaps and configuration design — 2026-12-21

Builds on `docs/REVIEW_2026-12-21.md` (security, ESL and voicemail fixes made today). That review covers *whether calls work*. This document covers *what the product should be*: the full feature list, which parts exist, and how a tenant gets configured and used. Paths are relative to the repo root.

**Contents**
1. The core problem: features are not modelled as features
2. Target design: tenant capabilities, settings inheritance and typed feature codes
3. Feature catalogue: FusionPBX parity matrix
4. Configuration flow (admin, zero → working tenant)
5. Usage flow (end user, phone and portal)
6. UI/UX improvements
7. Suggested order of work

---

## 1. The core problem

Today a "feature" exists in four disconnected places, and none of them is the source of truth:

| Place | What it does | Problem |
|---|---|---|
| `FeatureCode.Action` + `ActionData` (`api/models/feature_code.go`) | Decides what a dialled code does | `ActionData` is an untyped string. Its meaning is hidden in handler code: `check_own` / `check_any` for voicemail (`featurecodes/user_features.go:20`), `enable`/`disable` for forward and DND, `directed` / `group` for pickup, a slot number for park, a `|`-separated command list for custom. Nothing lists the allowed values, so the UI can't offer them. |
| Hard-coded code literals in handlers | Fallback behaviour | `fc.Code == "*72"` means "enable forward" (`user_features.go:38`), `"*78"` means DND on (`:89`), `"*8"` means group pickup (`call_control.go:28`). Renumbering a code changes what it does. |
| Feature-code "modules" (`api/models/tenant_provisioning.go`) | Seeds groups of codes into a tenant | A module is "enabled" if any code with a matching *action* exists. Turning a module off deletes its codes and nothing else. |
| `TenantProfile` flags and limits (`api/models/tenant.go:63`) | Plan: `FaxEnabled`, `RecordingEnabled`, `ConferencingEnabled`, `MaxExtensions`, … | Never enforced. `CheckLimit` has no callers, and `FaxEnabled` / `RecordingEnabled` / `ConferencingEnabled` are never read. |

Consequences you can hit today:

- **Two "voicemail" codes, no way to tell them apart in the UI.** `*97` and `*98` are both `action=voicemail`; the difference is the hidden `action_data` string. An admin creating a new voicemail code gets `check_own` by default (empty string falls through to it) without knowing it.
- **Voicemail can't really be turned off for a tenant.** Removing the voicemail module deletes `*97`/`*98`, but:
  - `*99<mailbox>` deposit is generated unconditionally for every tenant (`handlers/freeswitch/dialplan.go:557`), and is hard-coded in 4 places (`dialplan.go:208, 746`, `configuration.go:261`, `esl/modules/ivr/service.go:753`).
  - Call control still falls back to voicemail on no-answer/busy (6 sites in `callcontrol/service.go`).
  - "Voicemail" is still offered as a destination in IVRs, time conditions, inbound routes and ring groups.
- **Codes that make no sense when dialled.** `*1`/`*2` (blind/attended transfer) and `*82`/`*83` (record on/off) are *in-call* actions, but they are seeded as dialable codes. `*1`/`*2` have no `TransferDest`, so dialling them answers and hangs up (`featurecodes/custom.go:13`). There is no `bind_meta_app` / `bind_digit_action` anywhere, so no in-call DTMF features exist at all. *(`*1`/`*2` fixed 2026-12-25; see section 7, step 3. `*3` records a call in progress since 2026-12-26; `*82`/`*83` stay dialled codes for automatic recording.)*
- ✔ **`*67` was "Toggle Call Flow".** In North America `*67` is the caller-ID privacy code users expect. Fixed 2026-12-22: call flows switch on `*28`, and `*67` hides caller ID.
- **Settings had no inheritance** (since built, step 5). `Tenant.Settings` is an untyped JSONB blob. There was no FusionPBX-style *Default → Domain → User* settings layer, so "what does this tenant get by default" is answered by seed code, not data.

## 2. Target design

Three layers, each typed and each visible in the UI.

### 2.1 Capability modules (what a tenant *has*)

A Go-side registry, one entry per module. Everything else hangs off it.

```go
type Module struct {
    Key          string        // "voicemail", "recording", "fax", "conference", "queue", "paging", "parking", ...
    Label, Help  string
    DependsOn    []string      // "queue" -> nothing; "voicemail_to_email" -> "voicemail"
    Settings     SettingsSchema// typed: bool/int/enum/duration/destination/media, with defaults + min/max
    Functions    []Function    // dialable features this module provides (see 2.3)
    Destinations []DestType    // destination types it contributes to pickers ("voicemail", "queue", ...)
    Resources    []string      // tables/pages it owns ("voicemail_boxes") -> UI nav + API gating
}
```

A module's effective state for a tenant is resolved, in order:

1. **System default** (registry default, editable by the system admin).
2. **Tenant profile / plan** (`TenantProfile`): can *force off*, *allow*, or *force on*, plus limits.
3. **Tenant override** (tenant admin, only within what the plan allows).
4. **Extension / user override**, for modules that make sense per user (voicemail, recording, call forward, DND, follow-me).

When a module is **off** for a tenant, one function answers "is X enabled?" (`capabilities.Enabled(tenantID, "voicemail")`) and every layer uses it:

| Layer | Effect of "voicemail off" |
|---|---|
| Dialplan generation | No `*99` deposit extension, no `vmain`, voicemail codes skipped |
| Call control | No-answer / busy fallback goes to the extension's *next* fallback (or hangup), not voicemail |
| ESL modules | Voicemail module refuses with a clear log line, plays "feature not available" |
| API | `/voicemail*` routes return 403 `module_disabled` |
| UI | Nav item hidden; "Voicemail" removed from every destination picker; extension form hides the voicemail tab; anything that *already points at* voicemail is flagged (see 6, "where used") |
| Limits | `max_voicemail_boxes` enforced on create |

This replaces the current "module = set of feature codes" idea, which only covers the first row.

### 2.2 Settings inheritance (FusionPBX Default / Domain / User settings, typed)

FusionPBX's settings table is free-form (`category / subcategory / type / value`). Keep the inheritance, drop the stringly typing: each module declares its settings schema, and values live in one table keyed by scope.

```
setting_values(scope ENUM('system','profile','tenant','extension'), scope_id, module, key, value JSONB, locked BOOL)
```

- Resolution: extension → tenant → profile → system → schema default.
- `locked` at a higher scope stops lower scopes overriding it (plan-enforced values).
- The API returns the *effective* value **and where it came from**, so the UI can show "Inherited from plan *Basic* — Override".
- Examples of voicemail settings that belong here rather than as columns or hard-coded values: max message length, max messages per box, PIN min length, allow `*98` access without PIN from own extension, attach audio to email, delete after email, greeting max length, default greeting, keep-local-after-email, transcription on/off, email template.

### 2.3 Typed feature codes

A feature code becomes **digits → (module, function, typed params)**:

```go
type Function struct {
    Key         string        // "voicemail.check", "voicemail.deposit", "call_forward.set", ...
    Label, Help string
    Kind        string        // "dialable" | "in_call" (DTMF during a call, via bind_meta_app)
    Params      SettingsSchema// typed options, rendered by the UI as a form
    Captures    []Capture     // what a regex capture means: "mailbox", "extension", "slot", "number"
    DefaultCode string        // "*97"
}
```

Voicemail, as the motivating example:

| Function | Default code | Params (shown in the UI as a form, not a string) |
|---|---|---|
| `voicemail.check` | `*97` | **Mailbox:** caller's own / ask the caller / fixed mailbox · **PIN:** always / only when not own extension / never · **Skip to messages** (no main-menu) |
| `voicemail.check` | `*98` | Same function, Mailbox = *ask the caller*, PIN = *always* |
| `voicemail.deposit` | `*99` + mailbox | **Mailbox:** from digits / fixed · **Greeting:** unavailable / busy / none · **Skip instructions** |
| `voicemail.main` | `*4000` (FusionPBX "vmain") | none |

The `*97`/`*98` question becomes a visible choice: both are "Check voicemail", with different params. The same pattern removes every other magic string:

| Today | Becomes |
|---|---|
| `call_forward` + `ActionData: enable/disable`, `Code=="*72"` | `call_forward.set` — **Mode:** enable / disable / toggle · **Type:** all / busy / no answer · **Destination:** ask caller / fixed |
| `dnd` + `enable/disable`, `Code=="*78"` | `dnd.set` — Mode: enable / disable / toggle |
| `pickup` + `directed`/`group`, `Code=="*8"` | `pickup.group`, `pickup.directed` (capture = extension) |
| `park_slot` + slot in `ActionData` or capture | `park.to_slot` (capture = slot) / `park.retrieve` |
| `transfer` (`*1`/`*2`) | `transfer.blind`, `transfer.attended` — **Kind: in_call** (bound with `bind_digit_action`, not dialable) |
| `record` (`*82`/`*83`) | `recording.set` (dialled: automatic recording on or off); `recording.call` (`*3`) — **Kind: in_call** |
| `custom` + `a|b|c` | `custom.dialplan` — list of (app, arg) rows validated by `dialplan_guard.go`'s allowlist |

Data model changes:

- `feature_codes`: add `function_key` (replaces `action`), `params JSONB` (replaces `action_data` and the per-action columns `ParkLotName`, `WebhookURL`, `TransferDest`, …), `template_key` (which default it came from) and `customized bool`.
- Server-side validation of `params` against the function's schema on save; the handler reads typed params, never the code digits.
- Expose `GET /api/feature-functions` (registry with schemas) so the UI renders forms generically.
- **Defaults stay updatable.** Because each tenant code remembers `template_key`, the system can show "3 codes differ from defaults", offer "reset to default", and push new default codes to tenants that haven't customised them.
- **Conflict checking** on save: a code must not collide with another code, an extension number, a ring group / queue / IVR / conference extension, or a speed-dial pattern in the same tenant. (`*0X` speed dial and `*0` regex currently overlap any `*0…` code.)
- `*99` deposit becomes a normal `voicemail.deposit` code; the four hard-coded `*99` sites call one helper that looks up the tenant's deposit code (or route to the module in-process when one is not dialable).

### 2.4 Destinations: one registry

Every "send the call to…" field (inbound route, IVR option, IVR flow node, time condition, call flow, ring group timeout, queue timeout, extension no-answer, after-hours) should use the same destination type list, provided by the enabled modules. Today each form builds its own list (see section 6), and the server turns some of them into actions FreeSWITCH can't run (review: `NumberForm.vue:119`, `Routing.vue:636`). One backend `destinations.Resolve(tenant, type, id) → dialplan action` and one UI `<DestinationPicker>`.

### 2.5 Extensions, devices and apps (built)

An extension, a device and an app are separate things, and calling an extension rings all of its endpoints at the same time. This matches FusionPBX's device lines, and extends them to softphones and apps.

- **An extension** is a number and an identity: a person, a room, or a shared line. It has its own SIP login, so a phone set up by hand can sign in as the extension itself.
- **A device** is hardware the tenant owns. It has zero or more lines, and each line points at an extension.
  - A device with no lines is spare, or a common-area phone waiting for hot desking.
  - A device with lines for several extensions serves several people (reception, a shared desk).
  - The same extension can be on several devices.
  - `Device.user_id` only records who the device is issued to. It never decides what rings.
- **An app** (`ClientRegistration`) is one softphone, desktop app or mobile app signed in as an extension. Apps need the `softphone` module on for the tenant, and `softphone_enabled` on the extension (unset means yes).

**How ringing works.** `models.ExtensionEndpoints` lists the endpoints. The directory then writes a per-user `dial-string` that joins `sofia_contact` for:
- the extension itself,
- each device that registers with its own credentials (`d_<mac>`) and has a line for the extension,
- each allowed app.

Every path that bridges `user/<ext>@<domain>` (call control, ring groups, queues, dialplan XML) therefore rings the same set. BLF and speed-dial keys don't ring.

**Outbound identity.** A device that registers with its own credentials calls out as the extension on its first line. With no lines, it calls out as the extension of the person it's issued to.

**Applying changes.** Changing a device's lines, an extension's softphone switch, or the module flushes FreeSWITCH's cached directory entries for the affected users. Turning softphones off also clears those apps' registrations.

**API and UI.**
- `GET /api/extensions/:id/endpoints` lists the endpoints with live registration state, read from sofia's table.
- `POST /api/extensions/:id/device-lines` and `DELETE …/:lineId` put the extension on a device, or take it off.
- In the UI: Extension → Devices & apps, and Device → Lines & Keys.

**Gateways (built).** `Device.Ports` above 0 makes a device a gateway: a line's number is its port, ports may be empty, and removing one leaves the others alone. Its settings come from additions (`models/device_additions.go`), lines of `name = value` put into the rendered file whatever its format. Later ones win: profile, device, extension by type of device, then the port itself.

**Hot desking (built).** A device with "Allow hot desking" on is a shared phone. Anyone dials `*50` (or `*50<ext>`) on it, then their voicemail PIN. The phone gets a line for their extension, marked as a hot-desk login, as line 1, so it rings for them and calls out as them. `*51`, or the next person logging in, removes it. A person is logged in at one desk at a time.

**Still to do.** Per-endpoint ring order and delays (`ring_device_order` and the call-handling `ring_devices` override are stored but not used), and live device status in the device list.

## 3. Feature catalogue: FusionPBX parity

Rechecked against the code and the test server on 2026-12-30. "Not yet tried with a real carrier" and similar notes are checks still to make, not missing features.

Legend: ✅ works end to end · 🟡 exists but partial / broken (see review) · 🔲 UI or model only · ❌ missing.

### Call handling

| FusionPBX app | CallSign | Status | Gap |
|---|---|---|---|
| Extensions | Extensions, ExtensionDetail | ✅ | Calling an extension rings all its devices and apps. A phone can sign in with the number alias, and calls to the extension ring it too (2026-12-24). Ring time, hold music, language, caller IDs, call permissions, pickup groups, account code, ring tone, tags and call handling are set per extension or by its profile. So are limits on calls at once and on phones signed in with the SIP password, and several phones can now share an extension: before, the last to sign in replaced the others (2026-12-30). An extension or its profile can list the addresses its phones may sign in and call from (2026-12-31); saving signs out any elsewhere. Sending audio directly between phones isn't offered: recording, monitoring and phone codes during a call need it to pass through the server |
| Follow Me | extension fields + callcontrol, `*21` | ✅ | Up to 10 numbers, each with a delay and ring time; outside numbers through routes and permissions, "press 1" by default; admin and portal UI; `*21` toggles (2026-12-22) |
| Call Forward (all/busy/no-answer/not-registered) | extension fields, `*72/*73` | ✅ | Forwards to outside numbers go through outbound routes and the extension's call permissions; profiles can block them (2026-12-22). Busy, no-answer and not-registered forwards run after the call fails, and the code sets all four (checked 2026-12-24). Those three can also have a tenant default (2026-12-26) All three rang the forward on a live test: phone offline, busy and not answering (2026-12-30) |
| Call handling rules, extension profiles | Extension profiles, call rules | ✅ | Rules run: extension's own, then its forwarding, then its profile's (2026-12-22), then the tenant's forwarding defaults. Profiles set ring time, feature code access and forwarding outside, can lock parts of call handling, and can stop users changing theirs (2026-12-29). They name a class of service and tags for routing rules; the Outbound and International boxes are gone (2026-12-29). All of it runs as one list, and rules can have several steps (2026-12-29); one Call Handling tab shows and edits it, with "Try a call", for admins and in the user portal. Profiles can also set caller ID, location, emergency number and account code, and have routing rules of their own (2026-12-29); and hold music, language, ring tone, transcripts, voicemail and pickup groups (2026-12-29, `CALL_HANDLING_DESIGN.md`). A voicemail step can play its own greeting, and rules can ask whether the caller is a contact and whether the extension or a colleague is free (2026-12-30). People set their own status in the portal (available, busy, away, do not disturb) with a note, an end time and saved ones; colleagues see it in the softphone and directory, and rules can use it (2026-12-30) |
| Do Not Disturb | `*78/*79` | ✅ | Codes can be on, off or toggle (`dnd.set`); BLF keys watch DND (step 8) |
| Ring Groups | RingGroups | ✅ | Members kept on save, a timeout destination, and external numbers as members (checked 2026-12-24). A caller name prefix and a ring tone name per group (2026-12-26) |
| Call Center (queues, agents, tiers) | Queues, `*90/*91` | ✅ | Queue saves now apply live and tier 1 is offered calls at once (2026-12-22). `*22` toggles the agent in or out (2026-12-22). Callers can ask to be called back, and hear an estimated wait (2026-12-26). A wallboard shows callers, agents and callbacks (2026-12-26). Wrap-up time and missed-call delays reach agents (2026-12-26) Reports → Queues (2026-12-30): calls, answered, answered within a target, hung up and sent on, waits, by queue, day or hour, with each agent's calls and talk time, the last callers who gave up, and CSV. Left: calls an agent let ring aren't counted per agent |
| IVR Menus | IVR (XML options) + visual flow editor | ✅ | One engine (step 7): every menu is a flow graph run by the ESL IVR module. Speech input needs an ASR module and is hidden from the editor |
| Time Conditions | TimeConditions + Holidays | ✅ | Any number of windows, holidays and the condition's time zone (step 1, checked 2026-12-24) |
| Call Flows (day/night toggle) | CallFlows, `*28` | ✅ | The toggle saves only the flow's state; moved off `*67` (2026-12-22); BLF lamp per flow |
| Destinations (inbound DIDs) | Routing / NumberForm | ✅ | Server-generated actions from a destination type and target, with tests (step 1) |
| Outbound routes / dialplan manager | Routing, DialPlans, GlobalDialPlans | ✅ | One rule engine picks the route for every kind of call, and a route can match the digits exactly as dialled (2026-12-29); tenants have their own ordered rules, tried first, using trunks and routes the provider allows, with a "try a number" check (2026-12-29). A tenant rule can be for tagged extensions or certain hours, show one of the tenant's numbers, or send the call to something inside the tenant (2026-12-29). A tenant can connect its own carriers, as many as the provider allows, for calls out by its rules and in to its own numbers (2026-12-29). See `ROUTING_RULES_DESIGN.md`. Tenants have a Dial Plans page (list, form, on/off) that saves into the context their calls use (2026-12-29). toll_allow, outbound and emergency caller ID are applied, and routes send the dialled number (2026-12-21). Routes have a class in the form (Carrier routes). Each trunk can send the caller's number in From (`caller-id-in-from`), for carriers that only read that; `*67` calls show `anonymous@anonymous.invalid` there (2026-12-27). Text people save (names, prefixes) can use the switch's variables but never its commands, in the dialplan, the directory and live calls (`models.SafeExpansion`, 2026-12-26) A viewer shows the generated dial plan step by step, where each step comes from, and the way a call takes (2026-12-29) Not yet tried with a real carrier (`TRIAL_CHECKLIST.md`) |
| Conference Center / Conferences | Conferences, ConferenceConsole | ✅ | Users make, change and delete their own rooms in the portal; rooms list the numbers that ring them (2026-12-24). Conference settings are per room and all apply; administrators see and manage who is in a room, and past conferences list their people (2026-12-26) |
| Call Block | CallBlock | ✅ | Rules for incoming calls, outgoing calls or both: a number, a prefix, a pattern, or callers without a number. Incoming rules match every format carriers send; outgoing rules also cover forwards and faxes, never extensions or emergency numbers. Rules count the calls they stop, and the call's journey names the rule (2026-12-25). The provider has a list of its own for every tenant's calls (2026-12-29) |
| Call limits (toll fraud) | CallLimits | ✅ | Beyond FusionPBX. Outside calls and minutes an extension or a tenant may make in an hour or a day, by kind of call, set by the system, a plan or the tenant. At the limit: an email and a bell alert, and if chosen, further calls are refused. Checked where every outside call is routed, and counted live across servers. A tenant can also list the countries it may call. Emergency and toll-free calls are left out. New systems only warn (2027-01-02) |
| Alerts | QueueForm, TrunkForm, bell | ✅ | Beyond FusionPBX. One email when a caller waits too long, too few of a queue's calls are answered in time, a trunk stops working or addresses are banned, and one more when it's over (`services/alerts`, 2027-01-02). Trunks are judged by their registration or ping, and by calls that fail |
| Notes and results on calls | CallResults, CDR, History, Softphone | ✅ | Beyond FusionPBX. A note and a result from the company's list on each call, written in the softphone or from history, with a filter, a report and the `call.updated` event (2027-01-02) |
| Call Broadcast | CallBroadcast | ✅ | Calls a list of numbers or extensions and plays a recording or spoken text. Uses the tenant's outbound routes, call blocks and one of its numbers as caller ID. Each person has their own result; tries, calling hours, scheduling, pause and resume, and "press 9" opt-out. A module that is off until turned on. Checked live with test phones, not a carrier (2026-12-25). No answering machine detection |
| Paging / Page groups | Paging, `*81`, group number | ✅ | Every member's phone is dialled into the caller's conference with auto-answer headers; one-way or two-way, skips phones on a call (2026-12-22). Multicast paging is not supported |
| Intercom | `*80<ext>` | ✅ | Sends `Call-Info: answer-after=0` and `Alert-Info: info=alert-autoanswer`; checked live (2026-12-22) |
| Call Pickup / Intercept | `*8`, `**<ext>` | ✅ | Group and directed pickup work (step 8). Groups are set per extension under Call Handling |
| Parking (valet) | `*56`, `*57XX`, `*58XX` | ✅ | Slots follow the switch's own events, so parking by attended transfer (call `*56`, hear the slot, complete the transfer) works. A call nobody picks up can go back to whoever parked it. The return time and number of slots are inherited settings (2026-12-26) |
| Speed Dial | SpeedDials, `*0X` | ✅ | Company lists: each has a prefix starting with `*` or `#` and slots 0–999, and answers its own codes. Turning off the `*0` code, or a profile that disallows it, covers its list. Users see them under Contacts (2026-12-25) |
| Bridges | Bridges | ✅ | An extension number that rings an outside SIP address, with an optional backup address; a destination everywhere calls can be sent. System admins change them, as with trunks. Addresses that need a sign-in are trunks (2026-12-25) |
| Wake-up calls | WakeUpCalls, `sched_api` | ✅ | Scheduled calls (wake-up, reminder, check-in) are stored and rung by the API's worker, so they survive restarts. Press 1 to confirm or 2 to snooze, retries when unanswered or unconfirmed, outcome and `schedule.*` events, portal page, `/v1/extensions/{ext}/scheduled-calls`, and `*925` from the phone. `sched_api` wake-ups are gone. Still to do: escalation after the last failed try, a page in the user portal (`INTEGRATIONS_DESIGN.md` §7) |
| Hot desking | — | ✅ | `*50` log in with the voicemail PIN, `*51` log out, on phones with hot desking on (2026-12-22) |
| Eavesdrop / whisper / barge | — | ✅ | `*33` listen, `*34` whisper, `*35` barge, behind the Monitor calls permission (2026-12-22) |
| Dial-by-name directory | `*411`, extension page | ✅ | Spell part of a first or last name, hear the matches, press 1 (2026-12-22). Not yet an IVR option or recorded names |
| Last-call return / CLIR | Feature codes | ✅ | `*69` call return, `*67` hide caller ID (2026-12-22) |
| DISA | — | ❌ ⏸ | **Shelved (2026-12-31): not needed now.** If it comes back: off by default, a PIN for each person, a lock-out after wrong PINs, and the class of service decides what it may dial |
| Echo / MOH / tone tests | `*43`, `*44`, `*45` | ✅ | Hear yourself back, your own hold music, or a 1004 Hz tone (2026-12-27). A test ends after 10 minutes if nobody hangs up. Every tenant gets the codes once, unless it already uses them |
| Emergency (E911) notification | Locations, Tenant Settings | ✅ | When a call goes to an emergency number (dialled, forwarded or transferred there), the people on the tenant's list get an email or text at once with who called, the location and the callback number, and `call.emergency` goes to webhooks. Each call is recorded with who was told; the call record raises the alert if the live event was missed. Extensions have a location, else the tenant's default. 933 is marked as an address check (2026-12-25). The provider can set the trunks emergency calls use for everyone, a country, a tenant or a location, and sees which tenants have a number that goes nowhere; call blocks lift for an hour after such a call (2026-12-29). Registering addresses with the carrier is still done with the carrier |
| Number translations | — | ✅ | Tenant country; dialled numbers to E.164; inbound national formats (2026-12-21). System admins can add countries and emergency numbers (2026-12-30) |

### Media, messaging and fax

| FusionPBX app | CallSign | Status | Gap |
|---|---|---|---|
| Voicemail (+ to email, greetings, forward) | Go module, today's work | ✅ | Settings inheritance, transcription, `voicemail.*` typed codes, per-tenant off switch |
| Call Recordings | CallRecordings | ✅ | Automatic recording, one storage root, and retention: recordings past their tenant's retention are deleted hourly with their transcripts and summaries (2026-12-24) |
| Recordings (prompts) / Phrases | Recordings, Phrases | ✅ | Audio → Recordings (2026-12-30): upload any common format, record in the browser or have a voice read text; the system admin's are shared with every tenant. Audio → System prompts replaces a built-in prompt, for one tenant or for all, and restores the original. Audio → Phrases (2026-12-30): one message of recordings, spoken text, values from the call and pauses, chosen wherever a recording is, and when a caller joins a queue. CallSign puts it together per call, so FreeSWITCH's phrase macros aren't used |
| Music on Hold | Audio → Music on hold | ✅ | Playlists: name one, drop files, choose the default. Uploads are converted for both call qualities; the same page for the system admin's shared ones (2026-12-30). A tenant's uploads are its own streams (`tenant_<id>`, and one per folder) at every rate, started without a restart; its extensions, queues and conferences hold to them unless set otherwise, and the queue form lists them (2026-12-24) |
| Fax Server | FaxServer | ✅ | Receive into fax boxes, fax-to-email, inbox and per-leg tracing (F1a). Sending with preview, cover page, several recipients, retries, cancel, resend and forward (F1b). Negotiation policy with rules, learning, healing, retry escalation and a dry run (F2a). Delivery: endpoint ladder, email reports, signed and retried webhooks, sending on to a fax machine on an extension, sender notices (F2b). Bridging: a box passing calls to a fax machine (T.38 gateway, passthrough or audio), extensions marked as fax machines sending out through the routes, bridge learning (F2c). Operations: live view of faxes in progress, retention purge, drain before a restart (F3a). Fax detection on voice numbers, sending faxes to a box (F3b). Email to fax: a mailbox per box, sender allowlist, cover page from the email, replies on problems (F3c). Public API `/api/v1/faxes` with scoped API keys, idempotent POSTs and OpenAPI (F3d) Left: the page can't delete a fax box (the API can). Not yet tried with a real carrier or fax machine |
| SMS / Messaging | Messaging, Messaging Providers | ✅ | Hardened (M0) and connectors (M1, 2026-12-23): signed webhooks, inbound stored once, leased queue, forward-only statuses, connectors built from their own credentials with their own webhook URLs, connector chosen from the number, per-message history. Tenant event webhooks for messages (M2a): `message.received`, `message.sent`, `message.status`, signed, retried, ordered per message, with a delivery log. Per number (M2b): keep texts in CallSign or hand them only to integrations, email them (pictures attached), and send each conversation in order. STOP/START/HELP with opt-outs and replies, and plan limits per minute, day and month (M3a). Adapters: Telnyx, Twilio-compatible (any carrier with that API, M3c), and a generic HTTP connector in CallSign's own signed JSON format for any gateway (M3b); every connector has a request log. M3 is complete. Connectors at system/tenant level + CallSign HTTP format (`MESSAGING_CONNECTORS_DESIGN.md`) |
| Text-to-speech | Audio → Recordings, portal greetings, speech profiles that speak | ✅ | Greetings speak through speech provider profiles (OpenAI-compatible, Deepgram, ElevenLabs), system or the tenant's own, with a voice sample; env keys seed a profile once (step 8, 2026-12-23). Without one, FreeSWITCH's own voice makes the file (2026-12-30). Menus, phone codes, dial-by-name, reminder calls and broadcasts speak in the tenant's voice, and a menu step can have its own (2026-12-30). A monthly limit on the characters the system's providers speak for a tenant, from the system, its plan or its own limits; past it the built-in voice speaks, and audio already made still plays (2026-12-31). Providers that transcribe and that read aloud are chosen separately, for the system and for a tenant (2027-01-01) New recordings can be made where one is picked (menus, queues, broadcasts, reminder calls), mailbox greetings can be text, and everything can be heard before it's saved. AI usage by month is in Tenant Settings and, for every tenant, in AI Providers → Usage (2027-01-01). |
| Voicemail / recording transcription | System → Speech Providers; Tenant Settings → Call & voicemail defaults; portal Voicemail | ✅ | Speech provider profiles (T1). Voicemail transcription, automatic or on demand, with the transcript in the email, the portal, `voicemail.transcribed` and the public API, and a monthly minutes quota (T2, 2026-12-23). Call recordings, automatic (per extension) or on demand, each side of the call transcribed separately and named, in the player, the portal, `recording.transcribed` and the public API (T3, 2026-12-23). Tenants can use their own accounts when their plan allows it (`SPEECH_PROVIDERS_DESIGN.md`) |
| Email templates | System Settings / Tenant Settings → Email templates | ✅ | System-wide wording for voicemail, missed call and fax emails, which each tenant can override, with placeholders, preview and a test send (2026-12-22). One language; HTML mail not offered |
| Languages / sound packs | `call_handling.language`, `models/language.go` | ✅ | System, plan, tenant or extension; tenants can replace prompts. See [LANGUAGES.md](LANGUAGES.md) |

### Devices and endpoints

| FusionPBX app | CallSign | Status | Gap |
|---|---|---|---|
| Devices + provisioning templates | Devices, DeviceProfiles, DeviceTemplates | 🟡 | Templates can be edited, and phones have a Lines & Keys editor. Every tenant gets a provisioning secret when created, and older tenants were given one (2026-12-24) Tenant and device profiles set phone options. A device profile can set keys for all its phones (2026-12-30). Profiles, devices, extensions and single ports can add settings of their own, with a preview (2026-12-31). Still open: settings haven't been tried on real phones |
| Device lines (one device, many extensions; one extension, many devices) | Device lines + extension endpoints | ✅ | Built (2.5): lines ring, shared phones, spare devices, Devices & apps tab. Gateways have numbered ports, filled from a range of extensions, with a status for each (2026-12-31). Not yet tried on a real gateway |
| Device line keys / BLF keys | Lines & Keys editor | ✅ | BLF keys watch an extension, a park slot, DND, forward or a call flow, and the lamps follow (step 8). Device profiles add keys to all their phones, and every maker gets its own key codes (2026-12-30). Not yet tried on real phones |
| Softphone / apps per extension | `softphone` module + extension switch | ✅ | Built (2.5): apps ring with the extension, can be turned off per extension or tenant |
| Contacts / phonebook | Contacts | ✅ | Admin page with CSV import (preview, matched on phone number) and export. Names show on ringing phones, in the softphone and in call history. Yealink, Grandstream, Polycom and Snom phones can load them, if the tenant turns that on (2027-01-01). Still to do: a try on real phones; LDAP; a phonebook for Cisco and Fanvil |
| WebRTC softphone | Softphone | ✅ | Records a call in progress, and its keypad works during a call (2026-12-26; before, the button did nothing and the switch ignored the keys). Attended transfers place a second call, then join the two (2026-12-25). It rings aloud and on every portal page, carries on a call when the page changes, reconnects by itself, and runs in one window at a time (2026-12-30; before, only the open dialer page rang, and in silence). It also rings while it's closed (2026-12-30): the server sends an encrypted push, and the call waits for the app to open. Not yet tried with a real push service or phone |
| Firmware | FirmwareUpdates | ✅ | Uploaded in pieces, tried on one phone, then used for every phone of its models; phones are told and fetch it themselves. Built-in templates for Yealink, Grandstream, Cisco SPA504G and Snom D785. Not Poly, Cisco 8841, Fanvil or Snom 7xx. Checked with a stand-in phone, not real ones |

### System and administration

| FusionPBX app | CallSign | Status | Gap |
|---|---|---|---|
| Domains (tenants) | Tenants, TenantProfiles | ✅ | Limits are enforced on create (extensions, mailboxes, IVRs, queues, ring groups, conferences, phones, fax, users, texts), and the recording, fax, conferencing, WebRTC and broadcast flags are modules. Recording storage is enforced too: when it is full, new calls are not recorded and nothing is deleted; admins are emailed at 80% and when full (2026-12-26). A tenant can have its own extension limit, and a plan or tenant a limit on outside calls at once, in and out: over it callers hear busy and calls out are refused, but emergency calls always go out, and every call gets in for an hour after one (2026-12-27). Tenant admins' dial plans can only call extensions or use the outbound routes, so their calls are counted (2026-12-29); calls from a dial plan a system admin points at a gateway aren't. Texting is a module too, on by default, and the system tenant form has the real module switches (2026-12-27): with texting off nothing is sent except emergency alerts, arriving texts are kept quietly and STOP is honoured. The white label fields are still unread: see partner white-labelling below |
| Default / Domain / User settings | `setting_values` + extension/mailbox columns | ✅ | System, plan, tenant, extension profile and extension values with locks, for voicemail, recording, fax, scheduled calls, transcription and summaries, call handling (ring time, forwards, hold music, language, parking) and sign-in (2026-12-30). Queues and conferences are set one by one |
| Users, groups, permissions | Admin Users, Permission Groups | ✅ | A tenant's admin has full access or a permission group (2026-12-30). A group gives no access, view or manage in 16 areas, such as hours, extensions, numbers or outbound calls and trunks; the API checks it on every route, so an unlisted route is refused. Users, groups, sign-in, API keys, integrations, the email server and the audit log need full access. System admins still have everything |
| Gateways / SIP profiles / ACLs | Gateways, SipProfiles, ACLProfiles | ✅ | Restart reloads one gateway, and the page shows each gateway's real state (2026-12-24). SIP headers of your own on calls out, for system and tenant trunks (2027-01-01) |
| Registrations / SIP status | Devices → Signed In, SIP Profiles | ✅ | Tenants see every phone and app signed in now, with its address, software and connection, and can sign one out, or sign it out and keep it out (2026-12-30). System admins also see live sign-ins per SIP profile |
| CDR + statistics | CDR, Reports | ✅ | CDR posting fixed; `+`, direction and call journeys done (2026-12-22); post-dial delay and MOS are stored from each call (2026-12-24). Reports (2026-12-30): totals and call volume, calls made, answered and missed with talk time per extension, calls in to each number, queues and call quality, each with a CSV; days are the tenant's. Who answered is stored with each call. Left: a call that rang a group isn't counted as missed for each member |
| Operator panel | OperatorPanel | ✅ | Live calls, extensions and queues, dial, hang up and live captions (also in the softphone); transfer, park, record, listen in, whisper and join in (2026-12-30) |
| Audit log | AuditLog | ✅ | Export downloads the filtered log as CSV (2026-12-24) |
| Log viewer | SystemLogs | ✅ | Live lines from FreeSWITCH (over the event socket, so it can run elsewhere) and the API, filtered by source, level, text or call; debug lines only while someone asks. Its FreeSWITCH commands are in the audit log. The latest 5,000 lines are kept in memory, not on disk (2026-12-25) |
| Event guard (fail2ban) | security / banned IPs | ✅ | SIP bans use FreeSWITCH's source address, which is right. Behind a web proxy, the audit log, sessions, sign-in and provisioning limits, API keys and the request log all go by the client's own address, from a trusted proxy only (`TRUSTED_PROXIES`; empty trusts one on the same server) (2026-12-30) Bans are enforced by default (2026-12-31): the SIP ports are closed to the address, not the website or SSH. Not banned: private networks, addresses a phone signed in from in the last day, carriers that have called a number here, phones of a tenant that is off or on another server, and nobody while phones sign in again after a restart. A `.env` from before still says `SENTRY_BACKEND=log-only`; the Security page says how to change it |
| Backup / restore | — | ✅ | Nightly system backups (database and files) to local disk, kept N, with a Backups page and downloads; a restore command that checks the archive and the encryption key first; encrypted (age) off-site copies to S3-compatible storage; one tenant exported to an encrypted file from its page, and imported on another server with a preview first (`BACKUP_DESIGN.md`) |
| Hospitality | Hospitality, `HotelRoom` | ✅ | No hotel mode: replaced by generic capabilities each tenant configures separately (scoped API keys, event webhooks, request feature codes, scheduled calls, rename/reset endpoints; `INTEGRATIONS_DESIGN.md` §9). Example setup in `guides/HOSPITALITY.md`. The old `HotelRoom` page was removed on 2026-12-24; its guest names and links moved to extension names and the tag `room` |
| Multi-server | Servers | 🟡 | A standby server with a live copy of the database and files, that an admin tells to take over; an old server stays out when it comes back ([STANDBY.md](guides/STANDBY.md), 2026-12-31). Or several servers that work at once, each with its own tenants, run from one admin site ([SHARED_LOAD.md](guides/SHARED_LOAD.md), 2026-12-31); a tenant can be moved from one to another with its files. A carrier's call may arrive at any of them, and all use a trunk that signs in from one. Servers keep copies of each other's files, so a lost one's tenants have theirs when an admin moves them. The shared database can have a copy on another server, that an admin makes the main one for all of them. System admins get an email when a server or a copy is in trouble. None tried on real machines. System Logs, SIP Profiles and the Config Inspector let an admin choose the server. Next: takeover without an admin ([MULTI_SERVER_DESIGN.md](MULTI_SERVER_DESIGN.md)) |

### Commercial UC requirements (`docs/reference/UC Platform Comparison.xlsx`)

The spreadsheet scores Zultys, RingCentral, 3CX, Wildix, NetSapiens, 2600Hz, Bicom, Thirdlane and Enreach. Bicom scores highest (25), then NetSapiens and Wildix. FusionPBX isn't in it, but these are the requirements a hosted-PBX buyer compares on, so they are the bar beyond FusionPBX parity. (The file is local reference only and is gitignored.)

Status here is from a quick code search, so treat "?" as *verify*:

| Requirement | CallSign | Note |
|---|---|---|
| Self-hosting, multi-tenant per server | ✅ | Core design |
| Geographic redundancy | 🟡 | A standby server in another place ([STANDBY.md](guides/STANDBY.md)); phones and carriers are moved by DNS and by hand. Also needs the API-down static fallback from the review |
| Mobile app (+ PSTN transfer/callback) | 🟡 | The portal installs on a phone, and shows calls as notifications while it's closed: tapping one opens it and answers (2026-12-30, not yet tried on real phones). An iPhone needs it on the Home Screen, iOS 16.4 or later. No native app, so no full-screen ringing |
| Desktop app | ✅ | The portal installs as an app (Chrome, Edge, Safari) and shows incoming and missed calls as notifications, with Answer and Decline where the browser has buttons (2026-12-30). It has to be open |
| Third-party phone provisioning | 🟡 | Line-key editor built; every tenant has a provisioning secret 16 built-in templates from six makers. Still open: trying them on real phones |
| SMS/MMS, SMS group messaging | 🟡 | Telnyx, Twilio-compatible carriers and a generic HTTP connector; no group threads. Shared inboxes with members, and personal numbers ([SHARED_INBOX_DESIGN.md](SHARED_INBOX_DESIGN.md)): who sees what, one thread per person, pictures both ways, unread per person, claim/assign, resolve, the phone portal inbox, and `/v1/threads` with thread and sender in `message.*` events, tried end to end. Still to do: pictures through the API, `thread.*` events. **Blocked: group SMS/MMS** (several outside people in one conversation): a group text that arrives is kept one-to-one with the sender, with a note that replies reach only them (`SHARED_INBOX_DESIGN.md` §4) |
| Fax to desktop (T.38) | ✅ | T.38 per number or pair of numbers by rule, learned from failures, with fallback to audio (F2a); faxes pass through to a machine on an extension (F2c). Not yet tried with a real carrier |
| CDR, CDR for billing, account codes | ✅ | Call records carry billed seconds, hold time, the account code (the one the caller entered, else the one set on the extension), the outbound route and gateway, and a call class (internal, inbound, emergency, toll-free, a route's own class such as premium, else domestic or international by the tenant's country). The `cdr.created` webhook sends them, optionally outside calls only (2026-12-23, `INTEGRATIONS_DESIGN.md` §4.4). A routing rule, the provider's or a tenant's, can ask callers for a code first, checked against the tenant's list and then with its own system, or take any number just for the record. Rules can go by number lists, uploaded or fetched from an address ([ROUTING_RULES_DESIGN.md](ROUTING_RULES_DESIGN.md), 2026-12-29). Not yet: hold time on the answering side of inbound calls |
| Call recording | ✅ | Automatic recording with retention (see Call Recordings) |
| Call QoS reports (MOS/jitter) | 🟡 | Reports → Call quality (2026-12-25): average and worst MOS, poor calls, packet loss and post-dial delay, by day, extension, carrier, codec or where the audio came from, with the worst calls and a CSV. From the first leg only (what the PBX received from the caller's side); jitter isn't reported, and the ClickHouse copy doesn't carry quality yet |
| API for integrations, webhooks | 🟡 | Tenant API keys (scopes, fax box limits, allowed addresses, expiry, revoke, rate limit, audit) and `/api/v1` with RFC 7807 errors, `Idempotency-Key` and OpenAPI; first endpoints are faxes. Connectors and event webhooks (subscriptions, signed and retried delivery, dead letters, redeliver, delivery log) exist, with events for messages, calls, call records, voicemail, recordings, schedules and extensions. `integration.request` feature codes send signed requests through a connector, fire-and-forget or waiting for an answer that plays, says, transfers or hangs up. Since then (to 2026-12-24): extension, voicemail, scheduled-call, call, reset and texting (`/v1/threads`, `/v1/messages`) endpoints, extension tag limits on keys, `cdr.created`/`voicemail.*`/`schedule.*`/`extension.*` events, and pull subscriptions read by polling (`GET /v1/events`, long poll) or a server-sent event stream. Still to do: system keys, a CDR read endpoint, tag-limited keys on feeds; `User.APIKey` unused. Live `call.*` events are built (2026-12-25). The old `webhook.call` code sends no sign-in but does go through the address guard; it isn't offered for new codes (`INTEGRATIONS_DESIGN.md`) |
| Partner white-labelling | 🟡 ⏸ | **Deferred (2026-12-25): not a priority now.** Tenant whitelabel fields exist; needs a reseller tier (system → reseller → tenant) |
| Hospitality / PMS | ✅ | Generic API + webhooks (built through 2026-12-24); older PMS protocols as separate bridges (`INTEGRATIONS_DESIGN.md` §9) |
| Video conferencing | ❌ | Audio conferences only (mod_conference can do video; needs a WebRTC UI) |
| SAML/OIDC SSO, 2FA | ✅ | Built 2026-12-25 (`SIGN_IN_SECURITY_DESIGN.md` S1–S5): revocable sessions, authenticator codes with recovery codes, requiring them, OIDC single sign-on for admins (Entra ID, Google, Okta, any provider) and SSO only with emergency access admins. Not yet: SAML, passkeys, SSO for the phone portal |
| Call transcription, AI call summaries | ✅ | Speech provider profiles, voicemail and call recording transcription, language model profiles (Anthropic and OpenAI-compatible chat, with a Test), and AI summaries of voicemail and recordings (automatic or on demand, in the email, portal, player, API and `*.summarized` events) are built (T1–T5), with tenant and system summary templates (instructions, typed fields, language, versions, a preview) and an "outside AI providers" switch that keeps a tenant's calls on on-prem providers (T5b). Tenants can bring their own speech and language model accounts (plan switch, not counted in quotas, optional fallback to the system's, egress-guarded) (step 7). Live transcription is built, with captions in the operator panel, a limit on calls at once and automatic or on-demand starts. Next: system profile sharing (`SPEECH_PROVIDERS_DESIGN.md` §9) |
| Record on demand during a call | ✅ | An extension presses `*3` during a call to record it and `*3` again to stop (2026-12-26). The softphone's Record button and `POST` / `DELETE /v1/calls/{id}/record` (scope `calls:record`) do the same. The other person hears "recording started" too, unless the tenant turns that off. A recording ends when whoever started it leaves the call, and none of these can stop an automatic recording. Checked live with test phones, not a carrier. No pause for card numbers yet |
| Screen pops to CRM | ❌ ⏸ | **Deferred (2026-12-25): not a priority now; the softphone, user sign-in, contacts and calling are checked end to end first.** Pop = caller lookup + event to the portal/softphone; external CRMs can already use the `call.*` events |
| Microsoft Teams integration, Outlook presence | ❌ | Later |
| Per-user caller ID, caller ID by code/prefix | ✅ | Outbound caller ID per extension. A feature code can show one of the tenant's numbers, and a name, for one call (`caller_id.show`, 2026-12-27): the code then the number, e.g. `*41` for Sales. No such code is set up by default, since it needs a number chosen. Emergency calls ignore it, and a released number is refused. Checked live with test phones, not a carrier. The number goes out in Remote-Party-ID, and in From on trunks set to send it there |
| CID-based routing | ✅ | Caller rules on each number (2026-12-27): whole numbers, beginnings of numbers (+1512*) and callers who hide their number go to a destination of their own, with a ring tone name of their own if wanted. The first rule that has the caller decides, after call blocks. Shown on the call flow map and in each call's history. Checked live with test phones, not a carrier |
| Returning callers | ✅ | A number, or a queue, first rings whoever last called the caller or took their call, within a time that is set (2027-01-02). Skipped for hidden numbers, and when that person is busy, away, signed out or forwarding. Checked live with test phones, not a carrier |
| Missed-call texts, ready-made replies | ✅ | A number can text callers nobody answers, once a day each, with other wording outside set hours (2027-01-02). Answers arrive in the inbox, STOP ends it, and the call's history says whether it went. Tenants keep a list of ready-made replies for the inbox. Checked live with test phones and a stand-in texting gateway, not a carrier |
| Queue priority, skills and surveys | ✅ | Numbers, caller rules and menu keys can put callers ahead in every queue, or ask for a skill; the others are rung after a wait (2027-01-02). Up to three questions after the agent hangs up, with the answers on the call and in the queue report. Checked with real calls on the test stack |
| Sites (offices) | 🟡 | Step 1 of 4 (2027-01-02): people at a site get its caller ID, hold music, language, time zone and emergency address. Checked with real calls. Hours, reports and admins by site are next ([SITES_DESIGN.md](SITES_DESIGN.md)) |
| Distinctive ringing | 🟡 | A ring tone name per ring group and per number, sent in `Alert-Info`; a phone with a ring set up for the name plays it (2026-12-26). The group's name applies while it rings, then the number's again. Names that make phones answer by themselves are refused. Also reaches a queue's agents. A number's caller rules can give certain callers another name. Still open: choosing the phone's ring from CallSign (it is set in the device template) |
| Day/night toggle | ✅ | Call flows / toggles (see above), from a phone, a lamp key or the page |
| On-call voicemail notification | ✅ | An on-call list per mailbox (2026-12-27): people are called or texted in order, over up to five rounds, until someone presses 2 to take the message or opens it. The first person can change daily or weekly. Alert history on the Voicemail screen, and an email when nobody takes it. Still open: alerts only at set hours or for urgent messages, and taking a message by replying to the text |
| PC-to-desk-phone call control | ✅ | Click-to-call from call history and contacts rings the user's own phone, then connects through the dialplan (call permissions apply); `POST /v1/calls` for integrations. Still to do: `call.*` progress events |
| Scriptable call flow | ✅ | IVR flow engine (conditions, variables, web requests, SMS) |
| Pre-built chatbot | ❌ | Out of scope for now |
| Session/user-based licensing | 🔲 | `TenantProfile` limits are the hook; must be enforced first |
| Headset integration | ❌ | Softphone-side (WebHID) |

Two more products, feature by feature, are in [PRODUCT_COMPARISON.md](PRODUCT_COMPARISON.md) (2027-01-01).

Taken together, the spreadsheet adds four themes the FusionPBX matrix doesn't cover: **mobile/desktop clients**, **AI (transcription and summaries)**, **identity (SSO/2FA)** and **reseller/white-label tiering**. None of them blocks parity, but the reseller tier and enforced plan limits shape the capability design in section 2, so they are worth deciding now.

## 4. Configuration flow (admin)

### Today

A new tenant gets every feature-code module (`ProvisionFeatureCodes(tx, tenant.ID, nil)` in `models/provisioning.go:23`) and nothing else. The admin then has to know, unprompted, to: create extensions (which create mailboxes), buy/assign a DID (system admin only), build an IVR, create a time condition, point the DID at it, and check feature codes. Each form builds its own destination list, and nothing tells them when a step is missing.

### Target

**System admin: create tenant (wizard)**

1. **Basics:** name, domain, time zone, language, country (drives number normalisation and feature-code defaults, e.g. `*67`).
2. **Plan:** pick a `TenantProfile`. Shows the modules and limits it grants, with per-tenant overrides inline.
3. **Modules:** checklist of capability modules (voicemail, recording, fax, conference, queues, paging, parking, SMS, …) with their key settings, pre-filled from the plan. Turning one off shows what it removes.
4. **Numbering plan:** extension range, feature-code prefix, park slot range, conference range; validated for collisions.
5. **Numbers:** assign DIDs and default inbound destination.
6. **Starter content (optional templates):** "Small office" (5 extensions, main IVR, business-hours time condition, general mailbox), "Call centre", or blank. No vertical templates: industry setups (hotels etc.) are guides in `docs/guides/`, built from capabilities the tenant switches on separately.
7. **Review:** summary, then create. All of it is idempotent server-side (one `ProvisionTenant(spec)` call), so the same spec can re-run to add modules later.

**Tenant admin: setup checklist** on the Overview page, computed from data, each item linking to the fix:

- ☐ At least one extension registered
- ☐ Each DID has a destination (and the destination still exists)
- ☐ Business hours / time condition set
- ☐ Voicemail: email delivery tested (uses the existing Send Test Email path)
- ☐ Outbound route and caller ID set; E911 address set
- ☐ Feature codes reviewed (N differ from defaults)

**Per-object flow improvements** — see section 6.

## 5. Usage flow (end user)

| Task | Phone | Portal | Gap |
|---|---|---|---|
| Check voicemail | `*97`, MWI lamp | Voicemail page, play/delete | ✅ the portal menu shows how many are new (2026-12-28). A mailbox follows its extension: deleted with it, moved when its number changes (2026-12-28) |
| Change greeting / PIN | `*97` → 5 | UserGreetings, UserSettings | Upload route for greeting missing |
| Forward / DND / follow-me | `*72`, `*78` | UserSettings | Toggle codes; BLF lamps for forward/DND; one "Call handling" page that shows the effective chain (ring → follow-me → no answer → voicemail) as a picture |
| Queue agent | `*90/*91` | UserLayout queue toggle | Status-toggle code, break reasons, wallboard |
| Park / pickup | `*56`, `*58XX`, `*8` | Operator panel | Line-key/BLF provisioning so users don't need to memorise codes |
| See what codes exist | — | — | **Portal page "My feature codes"** generated from the tenant's enabled codes, printable as a quick-reference card |
| Fax | — | UserFax | Inbox of the user's own fax boxes (unread, view, PDF/TIFF), and sending from them with preview, pending and sent lists |
| Call history | — | History | CDR fields |

## 6. UI/UX improvements

Paths below are under `ui/src`.

### 6.1 What's wrong today

**Data is lost on save.** ✔ All fixed by 2026-12-21. These were bugs, not polish:
- ExtensionDetail never sent the permission checkboxes or the voicemail "Email Notification" field. Creating an extension also lost its name, email and profile, and a profile could never be removed (see the step 8 note).
- The tenant voicemail settings modal only showed a toast.
- `VoicemailBoxForm.vue` never loaded the record, and after save it redirected to a route that doesn't exist. Nothing linked to it; it is removed, and its routes open the list, whose dialog does the work.
- The IVR `buildPayload` dropped PIN, confirm key, TTS engine/voice, language and description.
- The QueueForm MOH list was fake, and its failover target listed extensions whatever type was chosen. It now lists silence and the tenant's hold-music recordings.
- The Hospitality star-code inputs were unbound and hardcoded `*78`, which clashes with DND. The PMS and service-code tabs saved nothing and are removed.
- The TenantProfiles "Hospitality" box was never saved, and "Concurrent Channels" was bound to `max_devices`.

**No shared destination picker.** At least 8 forms hand-roll their own destination type list, and most take free text:
- RingGroupForm :62
- QueueForm :142
- TimeConditionForm :111-164
- NumberForm :40
- NumberDetail :22
- Routing :444
- CallFlowForm :89
- ExtensionDetail :242

Routing.vue's inbound routes expose raw FreeSWITCH apps (`transfer`/`bridge`/`voicemail`), which also bypass the CallSign voicemail module.

**The same thing is managed in several places:**
- Inbound DIDs: 4 screens.
- Day/night: ✔ Toggles is now part of Call Flows (2026-12-29). Time Conditions remain a page of their own.
- Holidays: 3 lists.
- Voicemail settings: 4 places, and the PIN appears twice on ExtensionDetail.
- Tenant core settings: `TenantForm` (system) and `TenantSettings` (tenant).
- Star codes: defined in Feature Codes, Hospitality and Call Flows, with no conflict check.

**Feature codes UI** (`FeatureCodes.vue`):
- `action_data` is only shown for 5 actions, so `*97` and `*98` both read "Voicemail", and the difference can't be seen or edited.
- `*99` is invisible.
- Switching a module off deletes its codes, including customised digits, with no confirmation.
- `FeatureCodeForm.vue` is an older, unrouted duplicate.

**Per-tenant switches are cosmetic.** The TenantForm "Enabled Features" (Recording, Fax, Hospitality, Messaging) aren't read by any page or the nav. There are no switches at all for voicemail, conferencing, queues or IVR. TenantProfiles is a quota form, not a provisioning template.

**No onboarding.** ✔ Wizard and checklist added (step 6 in 6.3). Before that there were none, and creating a tenant just returned to the list. ExtensionDetail hides its Call Handling/Voicemail/Forwarding tabs until the first save. Extensions and their phones are imported from a CSV file since 2027-01-01, with a preview first.

**Nav hygiene:**
- Orphaned views: FeatureCodeForm, SpeedDialForm, admin `Users` (so tenant admins have no Users page), 8 System* views, ConferenceProfiles and Phrases.
- ✔ Fixed 2026-12-28: Sidebar.vue held a dead user menu with fake badges "3"/"5". It is gone; the portal menu now shows the real unread texts and voicemails.
- Confusing names: Call Flows / Time Conditions / Schedules; Messaging / Messaging Numbers / Chat; Bridges / Trunks. ✔ "DIDs & Routing" is now Numbers and holds only those.

### 6.2 Improvements, ranked

1. ✔ **Fix the data-loss bugs above** before any redesign.
2. **`<DestinationPicker>`** backed by the destination registry (2.4): type, then entity search, plus "external number", "voicemail of…", "hangup". Use it in every form.
3. **Real module switches** (2.1): they hide nav items, remove picker types and hide form tabs. Each shows "inherited from plan / overridden here".
4. **Feature-code form rendered from the function schema** (2.3): pick a function ("Check voicemail"), and its options appear as controls. Also show conflicts live, keep a "differs from default" badge with reset, and confirm before removing.
5. **Tenant wizard + Overview setup checklist** (section 4), with "create and continue" between steps.
6. **One "Numbers" screen** for DIDs: a friendly destination mode, with "advanced dialplan" behind a toggle (system admin only, validated by `dialplan_guard.go`).
7. **One "Business hours & overrides" area** that merges Time Conditions, Schedules, Holidays and Call Flows, with a single holiday list and a "what happens right now / at time X" preview.
8. **"Used by" panels and delete protection** on extensions, ring groups, queues, IVRs, recordings, MOH and time conditions.
9. **IVR table mode** (digit → destination, timeout, invalid, max failures) beside the canvas; remove the duplicate property panel.
10. **ExtensionDetail:**
    - One save with an unsaved-changes guard.
    - All tabs available on create.
    - Merge "No answer action" with the Forwarding tab.
    - A call-handling diagram (ring → follow-me → no answer → voicemail).
11. **Telephony defaults in TenantSettings:** default MOH, language/voice, voicemail defaults, recording policy, outbound caller-ID policy. These live in the settings layer (2.2).
12. **Split tenant config by role:** system admins edit plan, quotas and switches; tenant admins edit everything else. Remove the duplicated fields.
13. **Tenant Users page and bulk extension create/import.** Import is done: Extensions → Import takes people and their phones from a CSV file, all or nothing.
14. **Nav cleanup:** remove orphans and the dead menu, rename ambiguous items, and split inbound from outbound routing.
15. **Field validation and inline help:**
    - Number ranges and uniqueness.
    - PIN length from tenant settings.
    - E.164 format for DIDs and caller ID.
    - Errors shown on the field instead of toasts.
16. **User portal "My feature codes"** card, generated from the tenant's enabled codes.

## 7. Suggested order of work

> **Status (2026-12-21):** the voicemail slice of steps 2 and 3 is built, uncommitted.
> - **Modules:** `models/modules.go` resolves plan → tenant override → default, with `module_states` storage.
> - **Feature functions:** `models/feature_functions.go` defines `voicemail.check` and `voicemail.deposit` with typed params; codes gain `function`/`params`, and a startup migration converts existing codes.
> - **`*99`:** now a normal, renumberable code. Internal voicemail destinations use `vmdeposit-<box>`.
> - **Turning voicemail off** is enforced in the dialplan, call control, feature codes, the voicemail module and the API (`module_disabled`).
> - **UI:** Tenant Settings → Modules, plan modules in Tenant Profiles, typed options in the Feature Codes editor, and nav hiding.
> - **Destination pickers:** ~14 forms, the IVR flow palette, the call-handling rules and the voicemail tabs hide Voicemail while it's off. A record that already points at voicemail keeps showing it, marked "(turned off)". New-record defaults fall back to another destination. `ui/src/services/modules.js` has the helpers, and the router loads module state before tenant pages.
> - **Not done yet:** a shared `<DestinationPicker>` (each form still has its own list), limits, settings inheritance, and every other module. The raw dialplan app lists (`Routing` inbound actions, `GlobalDialPlans`) still offer FreeSWITCH's `voicemail` app, which isn't installed.

> **Status (2026-12-21, later):** extensions, devices and apps are separate (section 2.5). Calling an extension rings its devices and apps, and softphones are a module with a switch per extension. The step-1 blockers were audited again: all five are still open (details below).

> **Step 1 status (2026-12-21): done.** Each fix below has tests and was checked live on the FreeSWITCH test stack.
> - **Inbound DIDs:**
>   - A number is looked up with or without `+` and the NANP `1`, and only for enabled tenants.
>   - The route sets `domain_name`, `tenant_id` and `call_direction=inbound` before transferring into the tenant's context.
>   - Numbers store `destination_type` + `destination_target`. The target must exist in the tenant, otherwise the API returns 400. The dialplan resolves it at call time (an id or an extension). A raw `destination_action` is only for the `custom` type.
>   - On startup, older stored actions are rewritten as targets.
>   - Call blocks are evaluated in the dialplan, before the route.
> - **CDR:**
>   - `xml_cdr.conf` is served with basic auth.
>   - Tenant comes from `tenant_id`, then `domain_name`. An unknown tenant is stored as 0 and never given to tenant 1.
>   - Times come from the epoch variables. Caller and destination come from the caller profile.
>   - The list, export, reports and UI now use the real columns. `/cdr/export` is routed.
> - **IVR:**
>   - Every enabled menu gets a dialplan entry that hands the call to the ESL IVR engine.
>   - `ivr` destinations resolve by id, extension or UUID within the tenant.
>   - The IVR's own transfer nodes (queue, ring group, IVR, external) do the same.
> - **Ring groups and queues:**
>   - The forms send the model's field names. A partial update keeps the fields it doesn't name.
>   - Queue agents are tied to extensions, so their live status survives a save.
>   - mod_callcenter loads the queue and its tiers.
> - **Time conditions:**
>   - They save any number of windows (`rules`).
>   - The dialplan emits one extension per holiday date, then one per window, then a no-match extension. The condition's timezone is set inline.
>   - `break="never"` is gone. A window that crosses midnight is split in two.
> - **Migrations:** the 8 missing models are in AutoMigrate. A duplicate `CallRecording` entry was removed.
>
> **Follow-ups (also done):**
> - A queue caller who times out (`max_wait_time` or no agents) goes to the queue's exit destination.
> - Queue calls look up the queue within the tenant.
> - Queue, ring group, conference and extension dialplan entries set `domain_name`.
> - The CDR export uses the page's filters and downloads the file. The extension filter lists the tenant's real extensions.
> - Each queue agent appears once in callcenter.conf. `*90`/`*91` and status changes update the agent in every queue, matched by exact name (it was `LIKE`). An agent added to another queue keeps their current status.

1. ✔ **Finish the review's blockers** that every feature depends on: inbound DIDs with tenant context, CDR, IVR dialplan entry, contract mismatches (ring groups, queues, time conditions save payloads), missing migrations.
2. ✔ **Capability registry + enforcement** (2.1): one `Enabled(tenant, module)` used by dialplan, call control, API middleware and UI nav. Enforce `TenantProfile` limits and flags. Smallest useful slice: voicemail and recording.
   > **Status (2026-12-21): done.** Each item has tests and was checked live on the test stack.
   > - **Modules:** voicemail, softphone, call recording, conferences, call center queues and fax.
   >   - The plan's older flags (`recording_enabled`, `fax_enabled`, `conferencing_enabled`, `web_rtc_enabled`) now act as plan values for their modules. Setting the module on the plan also updates the flag.
   >   - The seed's Starter plan now really starts without recording and fax. GORM had been turning those `false` values into `true`.
   > - **When a module is off:**
   >   - Its API routes return 403 `module_disabled`.
   >   - Its pages and nav items are hidden, and its destination types leave the pickers and the IVR flow palette.
   >   - Its feature codes stop.
   >   - Queue and conference extensions answer with "cannot be completed" rather than falling through to outbound routing.
   >   - Queues are unloaded from or loaded into mod_callcenter without a module reload.
   >   - Call recordings stop.
   > - **Call recording actually works now.** Before this, nothing ever recorded a call.
   >   - Call control records calls to `record_inbound` extensions, from `record_outbound` extensions, and to numbers marked "record".
   >   - Outbound routes record calls from `record_outbound` extensions.
   >   - Recording starts on answer (`execute_on_answer`), so callers aren't pre-answered.
   >   - The CDR fills in the duration, file size and CDR link. An unanswered call's row and file are removed.
   >   - Retention came from the plan; it's now an inherited setting (step 5).
   >   - Call recordings are listed with `/recordings?kind=call`, separately from the audio library, because the two tables' ids collide.
   > - **Limits:** the plan's nine limits are enforced on every create path, returning 403 `limit_reached` with "Your plan allows N …".
   >   - At the voicemail box limit, an extension is still created, just without a box.
   >   - `GET /usage` reports each resource's count against its limit. Tenant Settings → Usage & Limits shows it; that panel had mock numbers before.
   >   - The plan editor edits all nine limits (empty means unlimited), and a limit of 0 now survives creation.
   >
   > **Left open:**
   > - Ring group members' own `record_inbound` setting is ignored. A simultaneous ring can't know who answers; the ring group's caller and number settings do apply.
   > - Calls bridged by the IVR, queue and conference engines aren't recorded.
   > - Limit checks aren't atomic, so two simultaneous creates can go one over.
   > - The fax module only gates the API and nav; fax receive isn't built yet.
3. ✔ **Typed feature codes** (2.3): function registry, `params` JSONB with migration from `action`/`action_data`, remove `fc.Code == "*72"`-style fallbacks, make `*99` a real code, move `*1/*2/*82/*83` to in-call bindings, conflict checker, feature-code form rendered from schema.
   > **Status (2026-12-21): done, except default tracking (below); in-call transfer codes followed on 2026-12-25.** Each item has tests and was checked live on the test stack.
   > - **Functions:** every dialable action is a typed function with its own settings: voicemail, call forward (on / off / toggle; all, busy, no answer or offline; number asked, dialled after the code or fixed), DND, day/night switch, parking, pickup, intercom, paging, recording, queue agent log in/out, speed dial, conference, go to a number, custom dialplan and webhook. `GET /feature-codes/functions` serves the schemas and the editor renders them.
   > - **Saving:** settings are checked against the schema. A setting that reads the digits after the code needs a pattern with a capture group. Custom dialplan rows go through the tenant dialplan allowlist on save and again when dialled. Webhooks must be http(s), and caller digits are URL-escaped.
   > - **Old codes:** codes still on `action` / `action_data` are converted at startup (`MigrateFeatureCodeFunctions`), and the API converts any sent the old way. Handlers no longer test `fc.Code == "*72"`.
   > - **Fixes found on the way:** most feature code prompts named sound files that don't exist, so callers heard silence. The day/night code changed a value nothing reads. `*82` recorded the feature code call itself. Speed dial ignored the speed dial lists. The feature code page crashed when a function had no settings and never showed the codes.
   > - **Clash check:** a number or pattern can't be saved when something else in the tenant answers it: extensions (and aliases), ring groups, queues, IVRs, conferences, time conditions, call flows, paging groups, speed dial lists and feature codes, on create and update (409 `number_conflict`). `GET /dial-codes/check` lets forms warn while typing; the feature code editor does. Two patterns are compared by sampling up to 3 digits after their prefixes. A speed dial list is served by the speed dial code with its prefix, so those two don't clash.
   >
   > **Left open:**
   > - **In-call codes built (2026-12-25):** during a call an extension presses `*1`, a number and `#` to send the other person there, or `*2` to speak to that number first; hanging up joins the two, `#` goes back. A tenant can change either code or turn it off, and a profile can turn it off for its extensions.
   > - **Record code built (2026-12-26):** `*3` during a call records it, and `*3` again stops. One service (`esl.StartRecording`) is behind the code, the softphone's Record button and `POST` / `DELETE /v1/calls/{id}/record`.
   >   - Checked with test phones: either side pressing it, an outside caller, a queue agent, hangup and `*1` while recording, a call already recorded automatically, and the module off. Each file had the caller on the left and the other side on the right.
   >   - Checked in a browser: the Record button and the keypad. The keypad had never worked during a call: it sent digits as SIP INFO, which the switch ignores. It now sends them in the audio stream.
   >   - With "Tell the other person" off, they still hear about a second of hold music while the presser's prompt plays; FreeSWITCH does that for every in-call code.
   >   - Not checked: a real carrier.
   >   - **Who can use them:** the directory binds the codes (`bind_digit_action`) on the calls an extension places and on the legs that ring it, never on an outside caller's leg. Other keys still reach the other side.
   >   - **Rules:** the number runs through the tenant's dialplan with the toll classes of the extension that transfers.
   >   - **How:** the key press runs the code's dialplan extension with a socket that isn't `async`; the second call is an `att_xfer` that runs after the socket closes. Modules no longer send `event-lock` for the applications that connect a call, which held the codes back until it ended.
   >   - **Also fixed:** hangup, transfer, hold and status for a desk phone read a call id nothing ever stored, so they never found a call; they now look the phone's leg up in FreeSWITCH. The transfer moved the phone itself instead of the person it was talking to. A caller transferred out of a ring group to an extension rang the group again.
   >   - **Checked live** with four SIP test phones: outside and internal calls, either side, a ring group, a queue, a call out through a bridge, numbers that don't exist, and codes changed and turned off.
   > - Default tracking: `template_key`, a "differs from default" badge, reset to default, and pushing new defaults to tenants.
   > - Provisioning a module's default codes doesn't run the clash check.
   > - A call flow's own `feature_code` field is matched by the day/night code, but isn't routed as a code by itself.
   > - Paging bridges all members at once; the first to answer ends the page for the others (unchanged; FusionPBX pages through a conference).
4. ✔ **Destination registry + shared picker** (2.4), with "where used" lookups.
   > **Status (2026-12-21): done, except the IVR flow editor (below).** Checked with tests and live on the test stack.
   > - **One registry** (`models/destination_registry.go`): extension, ring group, queue, IVR, time condition, call flow, conference, voicemail, outside number, hang up. Each type has its module and target kind.
   > - **One resolver:** `ResolveDestination` is used by inbound numbers, time conditions, call flows, ring group timeouts, and IVR options in both engines. A reference that isn't found becomes `UNALLOCATED_NUMBER`, never another tenant's item.
   >   - Ring group timeouts used to send an id (queue, ring group, IVR) to `transfer` as if it were a number.
   >   - IVR queue keys ran `callcenter <number>`, which isn't the queue's mod_callcenter name.
   >   - IVR sub-menu keys ran `menu-sub <number>`, which isn't a menu name.
   > - **Checked on save:** ring group timeouts, queue exits, time conditions, call flows and IVR options are refused (400) when they point at nothing in the tenant. A custom inbound action can't be empty.
   > - **`GET /destinations`** lists the types the tenant's modules allow, with its items, for every picker. **`GET /destinations/usage`** lists what routes to an item.
   > - **UI:** a shared `<DestinationPicker>` replaces the 11 hand-built lists. Items saved by id still show and are rewritten to the extension number on the next save. Delete confirmations list "Used by …". The time condition "continue" choice was removed: the server never supported it, and it hung up.
   >
   > **Left open:**
   > - The IVR flow editor (`IVRMenuForm.vue`, node canvas) still has its own lists.
   > - `ExtensionDetail`, `CallBlockForm` and `UserSettings` weren't converted.
   > - Renumbering an item doesn't update references to it (they store the extension number).
   > - Deleting a referenced item is warned about, not prevented.
5. ✔ **Settings inheritance** (2.2), starting with voicemail and call-handling settings.
   > **Status (2026-12-21): done for voicemail and ring time.** Checked with tests and live on the test stack.
   > - **Registry** (`models/settings.go`): each setting has a type, limits, a default and the lowest level it can be set at. Values resolve extension → tenant → plan → system → default. A system or plan value can be locked; values below it are then ignored and refused (403 `setting_locked`).
   > - **Storage:** system, plan and tenant values are in `setting_values`. Extension values stay in the extension's and mailbox's own columns (`call_timeout`, `max_messages`, `max_message_secs`, `attach_file`, `skip_instructions`), which are now nullable: null inherits. A one-time startup migration (`app_migrations`) cleared the columns that held the old hard-coded defaults; changed values were kept.
   > - **Settings in this slice:**
   >   - Voicemail: longest message (default 300 s; mailboxes were created with 300 but the engine fell back to 180), messages per mailbox, shortest message kept, skip the "record your message" prompt, shortest PIN, email new messages, attach the recording, delete after emailing (only when the recording was attached and the email was sent).
   >   - Call handling: ring time, used by the dialplan, the directory and call control (including follow-me).
   > - **API:** `GET/PUT /system/settings/values[/:module/:key]`, `/system/tenant-profiles/:id/settings[...]`, `/tenant/settings/values[...]`, and `GET /tenant/settings/extension?extension=N`. Each setting comes with its value, where it came from (with the plan's name), what clearing it gives, and who locked it. Extension and mailbox saves check values the same way; null clears.
   > - **UI:** one `<InheritedSettings>` panel in System Settings, the plan editor, Tenant Settings → Call & voicemail defaults and the Voicemail Manager's Settings modal (which only showed a toast before). The extension page has ring time and the mailbox's settings, and the mailbox edit form shows tenant defaults as placeholders.
   > - **Fixed on the way:** the extension's Voicemail tab wiped the mailbox PIN on every save and never saved the email address. The tenant "Voicemail message limit" field was stored but never read. Two modals slid under the sidebar.
   >
   > **Left open:**
   > - "Delete after emailing" and the email switches aren't tested live: the test stack has no mail server.
   > - `ExtensionProfile.CallHandling` is another override layer that nothing reads at call time. It should become a scope or be removed.
   > - Most other pages' modals still use `z-index: 100` and can sit under the sidebar.
   >
   > **More modules (2026-12-26): done.** Checked with tests, real calls and a migration on the test stack's database.
   > - **Call recording:** `recording.automatic` (off, calls received, calls made, all), down to the extension, and `recording.retention_days`, down to the tenant.
   >   - An extension's `record_inbound` and `record_outbound` are nullable: null inherits. `auto_record` sets both at once.
   >   - An extension profile can say always, never or nothing. Order: a locked plan or system value, the profile, the extension, then the tenant.
   >   - Ring group and queue calls ring no one extension, so the tenant's value decides for them, along with the caller's own and the number's switch. Queue calls weren't recorded at all before; now they are, from when an agent answers.
   > - **Faxes:** `fax.retention_days`, down to the fax box. Faxes with no box follow the tenant.
   > - **Scheduled calls:** snooze, extra tries and the time between them for new wake-up and reminder calls, from the form, the public API and the phone code.
   > - **Migration** (`settings_recording_fax_v1`): switches that were off and fax boxes at 90 days now inherit. A plan's own recording retention became a locked plan value, as tenants couldn't change it before. Extension profiles with recording off became "nothing said".
   > - **Fixed on the way:** a call answered before it reached an extension or queue (by an IVR, say) was never recorded, because the check for "already answered" always said no. The phone codes for recording, do not disturb and forwarding cleared no cache, so a call placed within a minute of `*83` could still be recorded. The tenant and system "voicemail limit" and "fax retention" fields were stored but never read; they're gone.
   >
   > **Parking and hold music (2026-12-26): done.** Checked with tests and real calls on the test stack.
   > - **Hold music:** `call_handling.hold_music`, down to the extension: automatic (the tenant's uploaded music, else the server's), silence, or one music folder. A tenant can't pick another tenant's, and a deleted folder falls back to automatic. Queues and conferences with no music of their own follow it, and so do parked calls.
   > - **Parking:** `call_handling.park_return_secs` (0 = never, the default) and `call_handling.park_slots`, down to the tenant. A park code's own time wins, unless a plan or the system locked the value.
   > - **Going back:** the call rings the extension that parked it, showing "Park 1" and the caller, then follows that extension's no-answer handling. The parker comes from the phone's transfer (`Referred-By`), the in-call transfer code or the leg that heard the slot. With no parker known, the call stays parked. The time is stored with the slot, so it survives an API restart.
   > - **Fixed on the way:** a call parked by attended transfer was marked as gone, so its slot looked free, the lamp went out and `*58` refused. The slots now follow `valet_parking::info` (`api/services/parking`). A park code's timeout used to end the call. `*56` in a lot other than the default found no slot until someone had parked there by number. Two calls parked at the same moment can no longer get the same slot.
   > - **Left open:** `*58` and the slot lamps know a slot by its number, so slots with the same number in two lots share a lamp.
   > - **Recording storage** (GB) in the plan and tenant forms is enforced since 2026-12-26.
   >
   > **Languages (2026-12-26): done.** Checked with tests and real calls on the test stack, in French (Canada) and Spanish (Argentina), with the rebuilt FreeSWITCH image.
   > - **Setting:** `call_handling.language`, down to the extension: the server's own, or an installed sound pack. Phones hear their extension's; callers from outside hear the tenant's, or the mailbox owner's when leaving a message.
   > - **Fallback:** the tenant's own version of a prompt, then the pack's, then English. Numbers use the language's say module, or are read digit by digit without one.
   > - **Fixed on the way:** a sound a tenant uploaded over a built-in one was listed as an override but never played.
   > - **FreeSWITCH image:** has every say module and gives each language the entry FreeSWITCH needs; without one it says nothing.
   > - **Found, not fixed here:** eight prompts the code asks for are in no pack, English included, such as "press 1 to accept" on forwarded calls.
   >
   > **Forwarding (2026-12-26): done.** Checked with tests and real calls on the test stack.
   > - **Settings:** `call_handling.forward_busy`, `forward_no_answer` and `forward_not_registered`, from the tenant to the extension: a number, or none. They start at the tenant, because extension numbers differ between tenants. Forwarding every call has no default.
   > - **Extension:** its own number, off, or the tenant's default. `forward_*_enabled` is nullable: null inherits. The phone codes, the portals and check-out's `clear_forward` follow the same three states.
   > - **Order:** the extension's rules, its own forward, its profile's rules, its no-answer action, the tenant's default, voicemail.
   > - **If nobody answers a forwarded call,** it goes to the extension's voicemail: its own forwards, its no-answer action, a rule's forward and the tenant's default. Before, it ended.
   > - **No loops:** a tenant default sends a call on once. After that it goes to voicemail, even through a ring group that leads back. The default's own extension, and a call from it, aren't forwarded to it.
   > - **Migration** (`settings_forwarding_v1`): forwards that were off now inherit. No tenant has a default until someone sets one.
6. ✔ **Tenant wizard + setup checklist** (section 4).
   > **Status (2026-12-21): done, with a smaller scope than section 4 (below).** Checked with tests and live on the test stack.
   > - **Wizard** (`/system/tenants/new`, which replaces the old create form): basics (name, domain, time zone), plan and per-module overrides, a block of extensions with mailboxes, incoming calls, an optional tenant admin, then a review of exactly what will be created.
   > - **Server:** `POST /system/tenants/setup` takes one spec. `?dry_run=true` returns the plan; every problem comes back as 422 with the field it belongs to. The wizard checks each step against the server before moving on, including plan limits, modules the plan excludes, taken domains, numbers and usernames, and extension ranges that would run past their digit count. Creating runs in one transaction (`models/tenant_setup.go`), so a failure leaves nothing behind.
   > - **"Small office" template:** a Reception ring group of every extension, a Mon–Fri 9–5 business-hours rule in the tenant's time zone, and a general mailbox after hours. The numbers point at the business-hours rule. The blank template points them at the first extension. Checked with a real call: number → rule → after hours → mailbox.
   > - **Checklist** (`GET /tenant/setup-checklist`, shown on the tenant dashboard until it's complete):
   >   - extensions exist and a phone is signed in (asked live from FreeSWITCH);
   >   - every number rings something that still exists;
   >   - business hours are set;
   >   - a mail server is set and every mailbox has an address;
   >   - outbound routes exist and callers have a caller ID;
   >   - an E911 address is on file.
   >
   >   Each item links to the page that fixes it (Tenant Settings now opens the section named in `?section=`). Items only a system admin can fix say "Ask your provider".
   > - **Fixed on the way:** new extensions' SIP passwords were built from the clock. They now come from `crypto/rand`.
   >
   > **Left open, against section 4:**
   > - Not re-runnable: a second run of the same spec is refused, not merged. Modules are changed afterwards on the tenant's Modules page.
   > - No country or language, feature-code prefix, or park and conference ranges in the wizard. Park slots stay at the standard 10.
   > - No IVR in the template, since there's no greeting to play yet. There's also no "Call centre" template and no CSV import.
   > - The checklist has no "feature codes differ from defaults" item, which needs default tracking (step 3). Voicemail email checks the settings but doesn't send a test message.
7. ✔ **One IVR engine.** Either route menus with a flow graph to the ESL engine (emit `route.IVR`) and keep XML only for flat menus, or convert flat menus to flow graphs on save. Finish or remove stub nodes (SMS, speech, database).
   > **Status (2026-12-21): done.** Checked with tests and live on the test stack.
   > - **Before:** step 1 already sent every menu to the ESL engine. Inside it, flat key-list menus ran on a separate, older loop with their own retry rules. `ivr.conf` was still generated for FreeSWITCH's own IVR app, which nothing called any more.
   > - **Now every menu is a flow graph** (`models/ivr_legacy.go`). A key list becomes Start → Menu with the same greetings, limits and keys:
   >   - Keys that send the call somewhere become menu options.
   >   - "Play sound" plays the sound and returns to the menu; "repeat" returns to the menu.
   >   - "Exit" and "hang up" hang up.
   >   - Running out of tries plays the exit sound.
   > - **Where the conversion runs:**
   >   - A one-time startup migration (`ivr_one_engine_v1`) converts stored menus and deletes their option rows.
   >   - The API converts a key list sent on create or update, then checks it like any flow.
   >   - The engine converts a menu it meets unconverted.
   >   - The editor's own browser-side converter is gone.
   > - **Removed:** the older key-list loop in the engine, the `ivr.conf` generator, and the IVR list page's modal, which couldn't be opened and dropped the keys and greeting on save. The list cards now show each menu's greeting and keys from its flow.
   > - **Stub nodes:**
   >   - **Send SMS** never worked: the IVR module was never given the messaging manager. It now sends through the tenant's providers. Not tested live, since the stack has no SMS provider.
   >   - **REST lookup** ("database") was a weaker copy of Web Request. It is retired, and saved ones become Web Request steps (their "empty" output follows "success").
   >   - **Speech input** stays hidden from the editor until an ASR provider exists (`SPEECH_PROVIDERS_DESIGN.md`). Saved flows that have one still run it.
   > - **Live check:** a key-list menu inserted the old way was converted on restart. A real call pressed 2 (heard the sound, back to the menu), then 1 (sent to voicemail 1001). The converted menu opens and saves in the editor.
   >
   > **Left open:**
   > - Test data has two "Main menu" IVRs on 8000 in tenant 1 from before the clash check.
   > - IVR table mode (6.2 item 9) isn't built.
8. **Parity backlog** from section 3, by value: pickup groups and BLF/line keys, eavesdrop (done), hot desking (done), directory (done), `*69`/`*67` (done), email templates (done), number translations (done), fax receive, backups (backups and restore done: `BACKUP_DESIGN.md`).
   > **Pickup groups (2026-12-21): done.** Checked with tests and live calls.
   > - **Before:** neither pickup code could work. `*8` ran `pickup <own ext>@domain`, but no call was ever offered under that key. `**<ext>` passed `ext@domain` to `intercept`, which takes a channel UUID. Nothing in the UI set an extension's groups.
   > - **Now:** both codes find the longest-ringing call to the target extensions in the caller's domain (by `presence_id`), then run `intercept -bleg` on it. The ringing phones stop with PICKED_OFF, and the caller is bridged to whoever dialled the code. Both ESL sockets stay open until the call ends; closing either one would hang the call up.
   > - **Groups:** `*8` covers the other extensions whose call groups include one of the caller's pickup groups. An extension's pickup groups default to its own call groups; setting them separately lets a receptionist answer for groups they aren't in. Both lists are set on the extension's Call Handling tab, normalised to "sales, support", and limited to letters, digits, `-` and `_`.
   > - If nothing is ringing, or the caller is in no group, the code plays "cannot be completed".
   > - **Live checks:**
   >   - `*8` from a group member answered a call ringing at 1001.
   >   - `**1001` from an extension in no group answered it too.
   >   - `*8` with no group, and `**1002` with nothing ringing there, were refused, and the call kept ringing.
   >
   >
   > **BLF lamps (2026-12-21): done.** Checked with a test SIP client subscribing like a phone, and live calls.
   > - **Before:** no lamp ever changed. The internal SIP profile shipped with four single-domain settings on: `force-subscription-domain`, `force-register-domain`, `force-register-db-domain` and `presence-hosts`. `force-subscription-domain` was set to an unset `$${domain}`, so every BLF subscription was stored without its tenant's host. Even with that fixed, no tenant domain was an alias of the internal profile: its `<domain name="all" alias="true">` got only "all" back from the directory. So presence for `1001@tenant` searched no profile's subscriptions.
   > - **Fixes:**
   >   - Those settings now default to off, as in FusionPBX, and a run-once migration (`sip_profile_multi_domain_v1`) turns them off where they still hold the shipped value.
   >   - The `purpose=gateways` directory answer lists every enabled tenant domain, so each becomes an alias of the internal profile. Creating a tenant (system page or wizard), or changing a tenant's domain or enabled flag, rescans the internal profile.
   > - **Extension lamps** are FreeSWITCH's own call presence: *early* while ringing, *confirmed* on a call. Two old overrides are removed:
   >   - an answer/hangup hook that set the lamp of the caller ID number;
   >   - a probe answer from a presence table nothing fills, which said "idle".
   > - **Feature lamps** (`models/blf.go` names them):
   >   - `dnd+<ext>` and `forward+<ext>` follow the codes, the admin page, the extension portal and the user settings page.
   >   - `flow+<code or number>` follows `*30`-style toggles and the call-flow page.
   >   - `park+*57NN` lights while a call is parked in slot NN. Its old sender used an invalid `presence in` command and never lit, and a phone subscribing mid-park now gets the right state.
   > - **Device form:** a BLF key now picks what its lamp shows (extension, park slot, DND, forward, call flow) and builds the value phones expect, such as `park+*5701`.
   > - **Also fixed:** the admin Forwarding tab never saved. The extension update ignored its fields. It now stores them, and refuses a forward that is on with no number.
   >
   > **Call permissions (2026-12-21): done.** The extension page's Outbound, International, Recording and Portal boxes, and the same switches on extension profiles, saved nothing and did nothing. Checked with authenticated SIP calls on the test stack.
   > - **Call classes:** each extension's directory entry carries `toll_allow`, from its profile when it has one, otherwise its own setting (`models/call_permissions.go`). "Outbound off" is `none`; "International off" is `local,domestic,emergency`; empty means no restriction.
   > - **Enforcement, on every outbound path:**
   >   - a guard at the top of each tenant context, before any route, so raw tenant dialplan routes are covered too. With outbound off, numbers of 7+ digits are refused; without international, `011`, `00` and `+` numbers other than `+1` are. Emergency numbers always go through;
   >   - system outbound routes check their own class against `toll_allow` before bridging;
   >   - call control's outbound routing reads `toll_allow` from the authenticated channel. It used to look the caller up by caller ID number, which a phone sets itself.
   >   - Refused calls end with `OUTGOING_CALL_BARRED`; phones see 403.
   > - **Routes get classes.** The seeded routes are local, domestic, international and emergency, and a run-once migration (`outbound_route_classes_v1`) classes existing routes from their prefix.
   > - **Classes of service (2026-12-24):** named sets of allowed calls per tenant (Classes of Service page). An extension pointed at one takes its `toll_allow` from it, over its profile and its own setting (since 2026-12-29 profiles name a class too, see the [design](CALL_HANDLING_DESIGN.md)), so changing what a group may dial is one edit, and the API's reset action switches a phone between them. Extensions also get tags, which API keys can be limited to.
   > - **Recording and portal:** a profile's Recording switch records its extensions' calls both ways. Portal access off refuses the extension's portal sign-in.
   > - **Saving:**
   >   - the admin extension update and create store the permissions;
   >   - `profile_id: null` now removes a profile;
   >   - create keeps the page's name, email, profile and voicemail switch;
   >   - deleting a profile copies its permissions onto its extensions, so no restriction is lifted;
   >   - a permission or profile change flushes the tenant's directory entries in FreeSWITCH, so the next call uses it.
   > - **Behaviour change on upgrade:** extensions on a profile with International off (the profile form's default) can no longer dial international numbers.
   > - **Not covered:**
   >   - ✔ Fixed by number translation (below): international now means a country code other than the tenant's.
   >   - ✔ Carrier routes now have a page (System → Routing → Outbound, `components/system/CarrierRoutes.vue`, API `/system/outbound-routes`): prefix and length or a pattern, digits to remove and add (with a live "Dialling … sends …" example), gateway plus failover, call class, order, on/off. The API validates all of it and works the class out from the prefix when left empty. Tested live: a route given the loop-back gateway from the page sent `INVITE sip:+14155550199`; marked international, the same call from an extension without International was barred with `OUTGOING_CALL_BARRED`.
   >   - The raw "Global Outbound" dialplan editor is folded under "Advanced" on that tab.
   >   - Number groups' default gateway, gateway priorities and routing rules are hidden (`groupCallRouting` in SystemRoutes.vue): nothing routes calls by them. Wiring them in, for per-number carrier choice, is a follow-up; until then carrier routes decide.
   >   - Signed-in portal sessions stay valid until they expire.
   >
   > **Email templates (2026-12-22): done.** Checked with tests and live mail to a local SMTP sink.
   > - **Before:** the voicemail, ring group missed-call and fax emails were fixed English text in Go. The fax subject wasn't MIME-encoded.
   > - **Now:** each email's wording comes from the tenant's own template, else the system's, else the built-in text. System Settings → Email templates sets the system wording (stored with tenant 0); Tenant Settings → Email templates overrides it for one tenant, and each page says which wording is in use. Both pages edit each one's subject and body. Placeholders are written `{caller_name}`; each email lists its own and they insert at the cursor. `{tenant_name}`, `{domain}`, `{date}` and `{time}` (tenant time zone) work in all three.
   >   - Saving checks for unknown placeholders, and saving the inherited wording unchanged removes the override. "Use the system wording" (or "the built-in wording") drops it.
   >   - A live preview fills sample values; "Send me a test" sends the draft to the signed-in admin through the server the tenant's notifications use (the global server on the system page).
   >   - Values go in once, as plain text, so a caller name containing `{x}` is not expanded. The subject is kept on one line.
   > - **Live checks:** a test send; a voicemail deposit with a custom template (recording attached); a ring group missed call with the default wording, then with a system wording, then with the tenant's override of it. The page saved, flagged a bad placeholder and sent a test.
   > - **Not covered:** per-language templates, HTML mail, and the password-reset email (system-wide, not per tenant). Fax-to-email was only built and unit-checked; there is no fax receive path to send one live yet.
   >
   > **Dial-by-name directory (2026-12-22): done.** There was none.
   > - **How it works** (`featurecodes/directory.go`, `directory.dial`, `*411` by default):
   >   - FreeSWITCH's mod_directory isn't in this build, so the search runs in the feature code module, with the stock English directory prompts.
   >   - The caller spells at least 3 letters of a first or last name on the keypad, ended with `#`. The code's "Search by" setting can limit it to first or last names.
   >   - Each match is read out by number, then its name (text-to-speech, in the tenant's voice) and extension. 1 puts the caller through, 6 or no key goes to the next, 4 back, `*` a new search.
   >   - Too few letters, no match, or more than 9 matches play the matching prompt and ask again, up to 3 times.
   > - **Who is listed:** enabled extensions with "Listed in the dial-by-name directory" on. The name comes from the extension's first and last name, or else its caller ID name. Placeholder names ("Extension 1001") are left out. "Directory says the extension number" can be turned off per extension.
   > - Both switches are on the extension page, and the API saves them on create and update. Before, nothing could change them.
   > - Every tenant gets `*411` once, unless it already uses the code.
   > - The journey shows "Searched the directory for 526: 2 found" and "Chose Jane Smith (1001)".
   > - **Tested:**
   >   - Unit tests cover keypad spelling, the name fallback and the search.
   >   - Live, with keys sent through `uuid_recv_dtmf`: searching 526 found Janet Adams and Jane Smith, in last-name order. 6 skipped to Jane, and 1 rang 1001.
   >   - Too few letters and no match played their prompts.
   >   - Hiding an extension (API) removed it from the results, and the extension page showed and saved the switch.
   > - **Not covered:**
   >   - No IVR option for the directory yet.
   >   - Names are spoken by text-to-speech, not a recording of the person's voice.
   >   - English prompts only.
   >
   > **Queue agent toggle (2026-12-22): done.**
   > - `*22` (`queue.toggle`, mode on / off / toggle) logs the caller in to every queue they're an agent of, or out if they're in. "On break" counts as in.
   > - It is added to every tenant once, unless the tenant already uses `*22`.
   > - The journey shows "Logged in to queues" / "Logged out of queues", or "Not an agent of any queue".
   > - Deleting a queue now deletes its agent rows. Left behind, they kept the extension an agent for `*90` / `*22`.
   > - An agent left in no queue is now removed from mod_callcenter.
   > - **Tested live:**
   >   - `*22` twice from 1002 logged it in, then out, in the database and in FreeSWITCH.
   >   - Deleting a test queue removed its agent from both.
   >   - `*22` from that extension was then refused.
   >
   > **Queues (2026-12-22): calls reach agents.** A live call into a queue was never offered to an available agent; after the queue's maximum wait it went to the exit destination. Three faults:
   >   - **Tier levels were off by one.** mod_callcenter holds a tier back until the caller has waited level × the tier wait. CallSign wrote tier 1 as level 1, so with escalation on (the default) nobody was offered a call for the first 30 s. Tier N is now written as level N−1 (`QueueAgent.SwitchLevel`, tested).
   >   - **Saves didn't reach FreeSWITCH.** A queue save only flushed the XML cache, which mod_callcenter doesn't reread. `syncQueueLive` (`handlers/callcenter_sync.go`) now reloads the queue's settings and adds, moves or removes its tiers. It also loads new queues and unloads renamed, disabled or deleted ones. New agents start with their saved status (normally Logged Out). Callers already waiting stay in the queue.
   >   - **Outcomes weren't recorded.** mod_callcenter reports `answered` / `cancel` in lower case, but the queue module checked for `Answered` / `Cancel`. Journeys now show "Answered by agent 1001" (read from the channel, because it is set just after the answer) and "Waited the queue's maximum time".
   > - The live queue stats asked about `support` instead of `support@<domain>`, so the waiting and agent counts were always empty. Fixed.
   > - **Tested live:**
   >   - A call into 8000 was answered by agent 1001, with escalation on.
   >   - With 1001 on break, the caller timed out to the exit destination, and both steps show.
   >   - Agent edits in the admin screen changed FreeSWITCH's tiers immediately.
   >   - Creating, renaming and deleting a queue loaded and unloaded it.
   > - **Not covered:**
   >   - Callers waiting when a queue is renamed or deleted are dropped from it.
   >
   > **Queue callbacks and estimated wait (2026-12-26): done.** Callers were promised a callback that was stored and never placed, and the wait time was read from a table that doesn't exist.
   > - **Placing callbacks** (`services/queuecallback`): every 3 s, one call per free agent.
   >   - An agent is free when they are Available or On Demand, past their wrap-up time and not on another call. Callers already waiting get agents first.
   >   - Outside numbers go through `models.PickOutboundRoute`, so routes, call blocks and call classes apply. Emergency, premium and the tenant's own numbers are never called. Numbers in other countries need the queue's setting, because caller ID can be faked.
   >   - The caller sees the queue's callback number, else the number they rang, else the tenant's default. The agent sees the customer's number.
   >   - The callback is only offered when it could be placed, and only confirmed once it is saved.
   > - **One call at a time:** each try is claimed in the database under a lock on the tenant, so several API servers, or a restart, don't call twice. A try whose result was lost ends as failed instead of being rung again.
   > - **End states:** `completed`, `failed` (out of tries, or the number can't be called) and `expired`, with the reason in `result`. Busy, no answer and line faults are tried again. A callback also closes if the caller rings back and reaches an agent.
   > - **Settings** (API and queue form): on or off, how many must be waiting, caller ID, tries (3), minutes between tries (5), hours before giving up (8), other countries (off).
   > - **Estimated wait:** call records now keep how long an answered queue call waited (`queue_wait_sec`). The estimate is the average of the queue's last 10 answered calls within an hour, for that tenant only, to the nearest minute. Under 30 s, or with no recent calls, nothing is said.
   > - Also fixed: the announced position was one too high when others were waiting, and a queue with a space in its name cut callers off.
   > - **Tested live** on a separate FreeSWITCH with a simulated carrier and phones:
   >   - A caller pressed 1, was rung once the agent logged in, and spoke to them.
   >   - An agent on a direct call wasn't given a callback until it ended.
   >   - Two API servers with one agent never had two callbacks up at once. Killing both, during ringing and during the conversation, caused no second call.
   >   - Busy and faulty numbers failed after their last try.
   >   - The spoken estimate used only that tenant's calls.
   > - **Not tested on a call:** a real carrier or desk phone, failover to a second gateway, callbacks to extensions, recording of callbacks, and blocked or international numbers (covered by unit tests).
   > - **Limits:**
   >   - While callers keep every agent busy, callbacks wait, and can expire.
   >   - A voicemail that answers a callback is put through to the agent.
   >
   > **Queue names with spaces, live conferences and queue position (2026-12-26): done.**
   > - A queue with a space in its name got no agents when it was saved, and stayed on the switch when renamed or deleted. Its name is now quoted in every command (`models.SwitchQueueName`). Quotes, backslashes and control characters in names saved before they were refused are left out (2026-12-28), so a name can't end the quotes early.
   > - `GET /conferences/live` was taken by `/conferences/:id` and always answered 404.
   > - The position in the queue is only announced when the queue's setting is on.
   > - The operator panel shows queues: callers waiting, agents ready and the average wait. It read the switch's list in a format the switch doesn't use, so it never showed any.
   > - The operator panel shows who is signed in, ringing, on a call or on hold, and the company's calls, read from the switch every 5 s (2026-12-29). It read a table nothing filled in, so everyone was "Offline", and it never showed a call.
   > - The tenant dashboard has its own figures (`GET /api/dashboard`, 2026-12-29). It asked for the system's, which tenant admins are refused, and read fields that were never sent. Trunks and SIP profiles are system-wide, so tenant admins no longer see those pages.
   > - Pausing or resuming an agent (`/queues/:id/agents/:agentId/pause` and `/unpause`) now reaches the switch and applies in all their queues. It only changed the database. An agent who isn't signed in gets a 409.
   > - An agent's status is saved only if the switch takes it, and the switch gets the old one back if saving fails (`esl.SetAgentStatus`, 2026-12-28). `*90`, `*91` and `*22` use it too: they used to confirm a change the switch had refused. Now the caller hears an error and the journey shows "Couldn't change the queue login".
   >
   > **Queue wallboard (2026-12-26): done.** Admin > Queues > Wallboard (`GET /api/queues/wallboard`, administrators only), refreshed every 3 s.
   > - **Each queue:** who is waiting and for how long, and what each agent is doing: ready, ringing, on a queue call, on another call, wrapping up, held after a missed call, on break or signed out. Agents can be paused and resumed there.
   > - **Callbacks:** the open ones in the order they are served, and up to 20 that ended in the last day with the reason. One that hasn't started can be cancelled (new state `cancelled`); one being rung can't.
   > - If FreeSWITCH can't be read the page says so, rather than showing empty queues.
   > - The Queues page shows real waiting counts and wait times; they were always 0.
   >
   > **Wrap-up time and missed-call delays (2026-12-26): done.** A queue's settings for these were saved but never reached its agents, who were rung again as soon as a call ended.
   > - **On the queue form ("Between calls"):** wrap-up after a call (default 10 s), the wait after not answering, declining or being busy (60 s each), and how many missed calls in a row put an agent on break (3; 0 = never). API: `wrap_up_time`, `no_answer_delay_time`, `reject_delay_time`, `busy_delay_time` (0 to 3600) and `max_no_answer` (0 to 100).
   > - FreeSWITCH has one set per agent. An agent in several enabled queues gets the longest delays and the lowest missed-call limit (`models.TimingsByAgent`). It is worked out again when a queue is saved, turned off or deleted.
   > - The unused per-agent `max_no_answer`, `wrap_up_time` and `no_answer_delay_time` fields are gone from the model; their database columns stay.
   > - The wrap-up time was sent as `discard-abandoned-after`, which is about callers who hang up. That now keeps FreeSWITCH's default.
   > - **Tested live:** the wrap-up pause, the wait after a missed, declined and busy call, going on break after two missed calls, joining and leaving a second queue, and a `mod_callcenter` reload.
   >
   > **Conference rooms and pages (2026-12-26): done.** The admin pages showed made-up people, the form didn't save the moderator PIN, and "wait for a moderator" and recording did nothing.
   > - **Each room has its own switch profile** (`room-<id>`, `models.ConferenceProfile`) for hold music, tones and waiting for a moderator. Before, rooms with the same profile name shared the first one's settings and PINs, also between tenants. PINs, the participant limit, the lock and recording are handled by the conference module before the call enters the room.
   > - **Moderator PIN:** needed for "wait for a moderator" and must differ from the PIN. In a room with only a moderator PIN, callers press # to join as participants. Moderators get into a full room and aren't muted. The conference goes on when the moderator leaves.
   > - **Recording** is automatic for a room or started from the live page. Files are ordinary call recordings (`conference_id`), and follow the recording module's switch and the tenant's announcement setting. The live API no longer takes a file path from the request.
   > - **History:** a session per meeting with everyone who joined and when. `GET /conferences/all/sessions` covers every room. After an API restart, people who left in the meantime are closed within about a minute, with that later time.
   > - **Live page:** `/admin/conferences/:id/live`, with mute, remove, lock, record and mute all. Portal users see how many people are in a room, not who.
   > - The `profile_name` field is gone from the model; its database column stays.
   > - **Tested live** with two phones: waiting, both PINs, join muted, lock, remove, recording with one and two people, and an API restart during a meeting. The admin pages were checked with sample data.
   >
   > **Paging (2026-12-22): done.** Paging didn't work at all:
   >   - The page groups screen sent `members`, but the API reads `destinations`, so no member was ever saved. Updates couldn't remove a member.
   >   - A group's own number (e.g. 800) wasn't in the dialplan.
   >   - `*81` bridged to every member at once, so the first phone to auto-answer took the page and the others stopped ringing.
   > - **How a page works now** (`featurecodes/paging.go`):
   >   - The caller enters a private conference (`page-<call uuid>`) as moderator, with `endconf`.
   >   - Each member is dialled in with `conference … bgdial`: auto-answer (`Call-Info: answer-after=0` and `Alert-Info: info=alert-autoanswer`), "Page <group>" as the caller name, and 10 s to answer.
   >   - "One-way" joins members muted.
   >   - "Skip phones already on a call" checks FreeSWITCH's live channels.
   >   - The caller's own phone is left out.
   >   - When the caller hangs up, every paged leg is hung up, including phones still ringing.
   >   - The journey shows "Paging <group>: N phones …, skipped (on a call): …".
   > - **Why `bgdial`:** FreeSWITCH's `conference_auto_outcall` variables did nothing in this build (checked by hand). FreeSWITCH also doesn't cancel pending `bgdial`s when the conference ends, so each leg gets its own `origination_uuid` and is hung up afterwards. Variable values with spaces are quoted, because the conference API splits its arguments on spaces.
   > - **Group numbers** are in the dialplan (`buildPageGroupDialplans`) and go to the feature code module with `page_group_uuid`.
   > - **Members:** extensions or ranges (`1100-1199`, up to 1000 numbers), matched against enabled extensions (`models/paging_members.go`, tested). Saves replace the member list and reject bad entries.
   > - **UI:** members are one extension or range per line, plus the caller name, "One-way" and "Skip phones already on a call".
   > - **Intercom** (`*80<ext>`) already sent both auto-answer headers. That was checked live and left as it was.
   > - **Tested live** with test phones that answer only when asked to auto-answer:
   >   - Dialling 8800 paged 1002 and 1003. Both answered by themselves and joined muted; the caller was moderator.
   >   - A phone on a call was skipped.
   >   - A phone that only rang was cancelled when the pager hung up, and no channels were left.
   >   - An admin edit replaced the member list.
   > - **Not covered:**
   >   - `*81` (which asks for the group) wasn't dialled live; it uses the same code after the group is chosen.
   >   - The call record doesn't say which phones answered.
   >   - Each paged phone also gets its own call record.
   >   - The members column counts entries, not phones.
   >   - No multicast paging.
   >
   > **Follow me (2026-12-22): done.** Follow me held one number. The admin extension page couldn't set it, nothing switched it from a phone, and the user portal saved its "Call waiting" switch into it. An outside follow-me number went through a loopback with no permission check.
   > - **A list of numbers.** Each number has a start delay, a ring time and "press 1 to take the call". Press 1 is on by default for outside numbers, so a mobile's voicemail can't answer. The list holds up to 10 numbers (`models/follow_me.go`, tested). Equal delays ring together; rising delays ring one after another. The extension's own phones ring from the start for its ring time. Older single-number data still reads.
   > - **One ring attempt.** Call control makes a single bridge with per-leg `leg_delay_start` / `leg_timeout`. It goes through the normal ringing path, so busy and no-answer rules, the no-answer action and voicemail still apply afterwards. Before, follow me went straight to voicemail.
   > - **Outside numbers** use the outbound routes directly (`pickRoute`, split out of `routeOutside`), as the extension, checked against its profile's "forward outside" and its call classes. Ring groups that include members' follow me now use the whole list, with the same checks.
   > - **`*21`** turns follow me on or off (`follow_me.set`: on, off or toggle) and is added to every tenant once. Turning it on with no numbers is refused, and the journey says why. It reuses the forwarding prompts, because the stock sounds have no follow me prompt.
   > - **UI:**
   >   - The admin Forwarding tab has a Follow me card with the list.
   >   - It also gains "Forward when no phone is signed in". Call control already used that setting, but the API and UI couldn't set it.
   >   - In the user portal, the fake "Call waiting" switch is replaced by real follow me.
   >   - The API refuses undialable numbers, times out of range, and "on" with no numbers.
   > - **Journeys** name the legs of dial strings with per-leg settings properly ("1001", not `[leg_timeout=…]user/1001`).
   > - **Tested live:**
   >   - 1002 rang with 1003 at once and 1001 after 6 s; 1001 answered at 8.3 s.
   >   - With +44… after 3 s through a carrier route and nobody answering, all legs rang, then "No answer" at 29.5 s, then voicemail.
   >   - `*21` turned follow me off, then on; from 1003, with no numbers, it was refused.
   >   - The admin Forwarding tab saved the list.
   > - **Not covered:** the portal page wasn't opened in a browser (it builds, and the API takes the list). Outside legs show the original caller's number, with no outbound caller ID option yet. Ring group "external" members still dial through a loopback.
   >
   > **Extension profiles and call handling rules (2026-12-22): done.** Rules could be created on extensions and profiles, but call control never read them. Profiles held a ring strategy and a "Voicemail" permission nothing used.
   > - **Rules run.** Call control checks them at four points:
   >   - any call, before ringing;
   >   - busy;
   >   - no answer;
   >   - unavailable (DND, or no phone signed in).
   >
   >   The first enabled rule, by priority, whose conditions all match decides.
   >   - **Conditions:** caller number or name (is, starts with, one of, regex …), time of day (`09:00-17:00`, past midnight allowed), days (`mon-fri`), dates (`2026-12-24 to 2027-01-02`), holiday lists. They use the tenant's time zone. A condition that can't be read never matches.
   >   - **Actions:** forward (with its own ring time), voicemail (any mailbox), reject (busy / unavailable / declined), find me (numbers together or one after another, then voicemail), ring only some kinds of device.
   >   - **Precedence at each point:** the extension's own rules, then its own forwarding / follow me / DND, then its profile's rules, then the default. A profile sets defaults; an extension overrides them. The extension page says so and names the profile.
   >   - **Engine:** `models/call_rules.go`, tested without FreeSWITCH. Journeys show `Rule "name": this extension's rule / its profile's rule`.
   > - **Profiles now set:**
   >   - **Ring time:** the extension's own, then the profile's, then the tenant's. The extension page shows "from the extension profile …".
   >   - **Feature codes:** all allowed by default; untick any. A code that's off plays "not authorized" and shows in the journey.
   >   - **Forwarding outside the PBX:** a permission, on by default.
   > - **Forwarding outside the PBX, fixed:**
   >   - Forwards, follow me and rules to outside numbers go through the outbound routes as the forwarding extension: its call classes must allow the number. Before, a forward bridged `user/<number>` and failed, and nothing checked permissions. An outside caller forwarded through a loopback could have reached any number.
   >   - A refused or unroutable forward falls through to what comes next (ringing, rules, voicemail) instead of ending the call.
   > - **No-answer action:** the extension's "No Answer Action" (voicemail / forward / hang up / queue) was stored and ignored. It is now the last step before voicemail.
   > - **Tested live**, with 1002 on a test profile (12 s ring time, `*78` off, forwarding outside off):
   >   - 1005 called: rang 12 s, then the extension's rule "Block 1005" rejected it as busy.
   >   - An outside caller: rang 12 s, then the profile's rule forwarded to 1001 for 8 s.
   >   - Forward-all to +44…: blocked by the profile; then, with it allowed, "no route"; then blocked by "no international". Each time the call carried on ringing 1002.
   >   - `*78` refused, `*79` allowed.
   >   - DND with an "unavailable" rule sent the call to mailbox 1005.
   >   - In the UI: the profile editor saved ring time and codes; the rule editor shows typed conditions.
   > - **Not covered:**
   >   - Ringing only some devices was not tested live, and neither were find-me rules.
   >   - Rules aren't applied to calls reaching an extension through a ring group or queue.
   >   - ✔ Per-profile BLF keys: on device profiles since 2026-12-30.
   >   - The `presence` condition.
   >   - Modals on ~35 pages open behind the sidebar in windows narrower than about 1140 px (z-index 100 against the sidebar's 1020). This predates the change.
   >
   > **Hot desking (2026-12-22): done.** Anyone can log in on a shared phone as their extension.
   > - **Setting:** "Allow hot desking" on a device's Lines & Keys tab. The device list shows who is logged in.
   > - **Codes:** a new "Hot Desking" feature code module, given to every tenant once:
   >   - `*50`: log in. The extension follows the code (`*501003`) or is asked for, then the extension's voicemail PIN. An extension without a PIN can't be logged into.
   >   - `*51`: log out.
   > - **How it works:**
   >   - The login is a device line marked `hot_desk`, put first so the phone calls out as that person.
   >   - Logging in replaces whoever was logged in there, and logs the person out of any other desk.
   >   - FreeSWITCH's and the API's cached directory entries are flushed at once, so the phone starts ringing straight away.
   >   - Journeys record "Logged 1003 in at Hot desk A", and refusals.
   > - **Fixed along the way:**
   >   - Phones and apps that sign in under their own name (`d_<mac>`) called out showing that name when their extension had no caller ID set. They now show the extension. Call records list the extension, and journeys say "Answered by Hot desk A" instead of the raw login.
   >   - Opening a device and saving it reset early media, codecs, T.38 and encryption: the API didn't return them to the form.
   > - **Tested live:** a test shared phone (`d_00156500d001`).
   >   - Refused with hot desking off, and for an extension with no PIN.
   >   - `*501003` + PIN logged in. 1005 calling 1003 rang the shared phone ("Answered by Hot desk A"). The phone calling 1005 showed as 1003.
   >   - `*51` logged out; 1003 then went to voicemail.
   >   - Saving the device in the UI kept the setting and the login.
   > - **Not covered:**
   >   - Automatic log-out (at a set time, or after idle).
   >   - Updating the phone's screen label: it shows the new line after its next provisioning check, not at once.
   >   - Only that extension's calls follow the person; their own desk phone (if any) keeps ringing too.
   >
   > **Call monitoring (2026-12-22): done.** Supervisors can listen to, whisper on or barge into an extension's call.
   > - **Codes:** a new "Call Monitoring" feature code module, given to every tenant once:
   >   - `*33<ext>`: listen. While listening, 1 talks to the other party, 2 to the extension, 3 to both, 0 back to listening.
   >   - `*34<ext>`: whisper. Only the extension hears.
   >   - `*35<ext>`: barge. All three talk.
   > - **Permission:** "Monitor calls" is a new permission, on profiles and on extensions without one. It is off by default. Codes work only for a signed-in extension that has it, only on its own tenant's extensions, and never on itself.
   > - **Finding the call:** the monitor joins the extension's answered leg, the same channel lookup pickup uses.
   > - **Call history:** both calls' journeys show it: "Monitoring 1002's call: listening" on the supervisor's, "Monitored by 1001" on the monitored call. A refusal shows as "Not allowed to monitor calls".
   > - **Tested live:** 1005 called 1002; 1001 dialled each code.
   >   - Without the permission, the code was refused.
   >   - With it, FreeSWITCH ran eavesdrop (with DTMF), eavesdrop as whisper, and three-way. The monitor stayed until the call ended. Both journeys were right.
   >   - The audio was checked on 2026-12-30: `*34` was heard by the person the extension was talking to, not by the extension. Fixed. `*33` and its keys were right.
   > - **From the operator panel (2026-12-30):** Listen in rings an extension with the same permission, then listens, whispers or joins in. Both journeys also name the admin.
   > - **Not covered:** listening in the browser without a phone; a "beep" so the monitored people know.
   >
   > **Call records and call journeys (2026-12-22): done.**
   > - **Fixed:**
   >   - A dialled `+` was stored as a space: variables were decoded as a query string. Caller profiles aren't encoded at all.
   >   - Direction was FreeSWITCH's leg direction, so every call a phone placed was "inbound". It is now the PBX's: inbound on a number, outbound to a carrier or outside number, local otherwise (`models.CallDirectionOf`).
   >   - A one-time repair (`RepairCallRecords`) fixes stored records.
   > - **Call journey.** Each call record expands to its whole path, in order with times: the number it came in on, IVR menus and keys pressed, time conditions, ring groups and who rang, who answered (or no answer / busy), forwarding, DND, follow me, voicemail and whether a message was left, queues, feature codes, number translation, route and gateway, how it ended and who hung up.
   >   - **Storage:** steps live in `call_events`, keyed by the call's UUID.
   >   - **Who logs what:** the ESL modules log their own decisions. Call record intake adds what FreeSWITCH saw: the start, XML dialplan transfers (time conditions, call flows), the route and gateway, the end.
   >   - **Merging:** FreeSWITCH steps a module already describes are dropped when the journey is read (`models.MergeJourney`), since the two arrive separately.
   >   - **Timing:** module steps are stamped on FreeSWITCH's clock (`SyncSwitchClock`), so skew between machines can't reorder a journey.
   >   - **Retention:** steps are pruned with their call records.
   >   - **UI:** `GET /cdr/:id/journey`. The call history rows expand to the journey plus a summary (connected after, talk time, why it ended, call ID). This replaces the old details modal, which showed placeholder codec/MOS data and a fake player. The table scrolls sideways instead of clipping columns.
   > - **Call-handling bugs the journeys exposed, fixed:**
   >   - **IVR:** the IVR hung up every call after sending it to a destination (key 1 → ring group dropped the call).
   >   - **Ring group no-answer:** the ring group's no-answer destination re-entered the ring group (`ring_group_uuid` stayed set) and then dropped.
   >   - **Hand-offs:** a module handing a call to another module could drop it when its socket closed after the next one had started; FreeSWITCH clears the channel's "controlled" flag. All transfers between modules now go through `esl.Call.HandOff`, which lets go of the socket at once.
   >   - **Ring group after hang-up:** a ring group no longer routes a caller who has already hung up.
   > - **Tested live:**
   >   - number → IVR → key 1 → ring group → 1002 answers;
   >   - the same with nobody answering → the group's no-answer destination rings 1001;
   >   - 1005 → 1002 over SIP (1002 hangs up first);
   >   - busy → voicemail with no message;
   >   - an international call with no route;
   >   - `*67` → number translation → Long Distance route via the loop-back gateway.
   > - **Not covered:**
   >   - Calls transferred by a phone (blind or attended) don't link their two records.
   >   - Ring group members on loopback/external legs show the number, not a name.
   >   - Journeys for calls made before this change are empty.
   >   - The leftover MOS/PDD columns still show zeros.
   >
   > **`*67` and `*69` (2026-12-22): done.**
   > - **`*67` + number** (or `*67` alone, which asks for the number) calls without showing the caller's number. The number then goes through the dialplan as if dialled, so translation, permissions and routes apply.
   >   - Carriers get the real number in P-Asserted-Identity with `Privacy: id` (RFC 3325), which billing and E911 need. From and the display name say Anonymous.
   >   - Emergency numbers are never hidden.
   >   - `featurecodes.handleCallerIDBlock`; the dialplan's caller ID step hides the name.
   > - **`*69`** calls whoever last called the caller's extension.
   >   - Call control records the last caller as the extension starts to ring, even when DND sends the call elsewhere (`models.LastCaller`, one row per extension).
   >   - Callers who withheld their number can't be called back.
   >   - Only digits are ever dialled, so a caller ID spoofed as `*72…` can't run a feature code on the callee's line.
   > - **Call flows** switch on `*28`. The migration (`MigrateCallerIDFeatureCodes`) moves each tenant's `*67` call-flow code to `*28` and adds `*67`/`*69`. A tenant already using `*28` keeps `*67` for its call flow. Each call flow's own code (`*30…`) and its BLF lamp are unchanged.
   > - **Also fixed:** the feature code module hung up every call when a handler returned, which cut off codes that hand the call on. Go to, speed dial and conference join were affected, not only `*67`/`*69`. A handler that transfers now keeps the call up (`transferTo`).
   > - **Tested live:**
   >   - `*6714155550199` through the loop-back gateway sent `From: "Anonymous"`, `Privacy: id` and the number in P-Asserted-Identity. A plain call afterwards was unchanged.
   >   - After 1001 called 1005, `*69` from 1005 rang 1001. With no caller recorded it played "cannot be completed".
   > - **Not covered:**
   >   - Calls to a ring group don't set its members' last caller.
   >   - `*69` doesn't announce the number before dialling.
   > - **Found, then fixed (2026-12-22, below):** call records stored a dialled `+` as a space, and outside calls as "inbound".
   >
   > **Number translation and tenant country (2026-12-21): done.** Routes, the international rule and incoming number matching all assumed North American dialling, and carrier routes couldn't match a number dialled with `+`.
   > - **Country** is a tenant setting (Tenant Settings → General; `models.Countries`: 19 countries, the US by default). Each country has its calling code, international prefix (011, 00, 0011) and national number format.
   > - **Translation:** every outside number an extension dials becomes E.164 before anything else sees it. For a US tenant 4155550100, 14155550100 and +14155550100 are all +14155550100, and 011 44… is +44…. For a UK tenant 020… is +4420… and 00 1… is +1…. Extensions, feature codes, emergency and other short numbers stay as dialled.
   >   - The dialplan does it with a `transfer` per rule at the top of each tenant context (`numberTranslation`). Call control does the same in Go (`Country.ToE164`). Both use one rule list (`Country.DialRules`).
   > - **International** means outside the tenant's country (`Country.IsInternational`), in both the dialplan guard and call control. A route's own class now only restricts for classes the number can't decide (premium and custom ones): one system route carries national calls for one tenant and international calls for another.
   > - **Carrier routes** match E.164.
   >   - A `+` prefix is allowed. Lengths count digits, and Strip Digits counts the `+` as one.
   >   - The dialplan and call control share one matcher (`DefaultOutboundRoute.Pattern`/`Send`). Call control used to ignore patterns.
   >   - Seeded routes were migrated once (`RoutesToE164`) so carriers receive the same digits: `1`+11 became `+1` (strip one more), and `011` became `+` (strip the +, add the 011 back).
   >   - Only the first matching route is tried (with its failover gateway), as in call control. The dialplan used to fall through to every later match, so a carrier refusing a +1 number got it again via the international route.
   > - **Incoming:** numbers carriers send in the national format of any tenant's country (020…, 44…) match the stored E.164 number. Call blocks are saved in E.164 using the tenant's country.
   > - **Also fixed:** the tenant settings page saves its sections in parallel, and each section's handler wrote back the whole settings object it had read, so the last to finish undid the others. A new time zone or country was lost. Each save now merges only the keys it changed, under a row lock (`saveTenantSettingsChanges`).
   > - **Behaviour changes on upgrade:**
   >   - North American 10- and 11-digit numbers now go out by the long-distance (`+1`) route, sending 11 digits, where 10-digit numbers used to take the local route.
   >   - A failed bridge ends the call with its cause instead of trying later routes.
   > - **Tested live** through the loop-back gateway:
   >   - US tenant: four forms of a number all sent `14155550199`, and +44/011 44 sent `011442071234567`. With International off, +44 and 011 were barred and domestic calls went out.
   >   - After switching the tenant to the UK from the settings page: 020… went out as national, +1 and 00 1… were barred, and 4155550199 found no route.
   >   - Incoming 02071234567, 442071234567 and +442071234567 reached the extension that number rings.
   > - **Not covered:**
   >   - ✔ Emergency numbers are one list for every country (911, 112, 999, 000…), not per country. 2026-12-30: system admins add a country's own, and countries that aren't built in (Global Settings → Countries).
   >   - ✔ The new-tenant wizard didn't ask for a country. It does now.
   >   - ✔ System numbers are read as North American. 2026-12-30: as the provider's country (`DEFAULT_COUNTRY`).
   >   - Incoming caller IDs aren't rewritten to E.164 yet.
   >
   > **Outbound caller ID (2026-12-21): done.** Calls to outside numbers went out with the extension number (`1005`) as caller ID. The directory set `outbound_caller_id_number`, but no route used it; emergency caller ID and the tenant's "Fallback caller ID" were unused too. Checked live by looping calls out through a test gateway and reading the INVITE.
   > - **Resolution** (`models/caller_id.go`):
   >   - outbound: the extension's own caller ID, then the tenant fallback; the name falls back to the tenant's name;
   >   - emergency: the extension's emergency number, then its location's E911 number, then the default location's, then the outbound caller ID.
   >   - Directory entries carry the resolved values, for devices with their own credentials too.
   > - **Applied on every outbound path:** a step at the top of each tenant context sets the effective caller ID for 7+ digit or `+` numbers, and the emergency one for emergency numbers. Call control's outbound routing does the same from the channel.
   > - **Extension page:** a Caller ID card for the outbound name and number and the emergency callback number, offering the tenant's numbers. It warns when outside calls would show the extension number. Numbers are checked (digits, optional `+`), including the tenant fallback.
   > - Changing a caller ID, the tenant fallback or a location flushes the tenant's directory.
   > - **Found on the way: 911 dialled nothing.** System routes always cut their prefix off and ignored Strip Digits, so the Emergency route (`911`) sent an empty number, long distance dropped its 1 and international dropped `011`. Routes now send the dialled number less exactly the route's Strip Digits, as call control already did. **Behaviour change:** routes with a prefix and Strip Digits 0 now send the prefix to the carrier.
   > - **Not covered:**
   >   - The `From` user is still the gateway's username unless the trunk is set to send the caller's number there (on the trunk form since 2026-12-27); the caller ID goes in Remote-Party-ID.
   >   - ✔ Fixed the same day: the extension page's Phone Numbers tab read fields the numbers API doesn't have (`number`, `extension_id`), so it showed nothing assigned and its Assign did nothing. It now lists the numbers whose destination is this extension, links each to its routing, and sends a number here after showing where its calls go now.
   >
   > **Left open in this step:**
   > - ~~Per-profile keys~~ **Done (2026-12-30).** A device profile has busy lamps and speed dials for all its phones, numbered after each phone's own lines and keys (`models/device_keys.go`). A do not disturb or forward key can mean the phone's own extension. Found on the way, and fixed for keys set on a single phone too:
   >   - Phones were sent the key types as words (`blf`, `speed dial`), which their makers don't use. Each maker now gets its own codes. The formats come from the makers' guides and open-source templates, and need a try on real phones, Poly speed dials above all.
   >   - Pressing a key for a parking slot, do not disturb, forward or call flow did nothing: the phone dials the lamp's name, such as `park+*5701`, which no route answered. It now runs the feature. Checked with live calls.
   >   - A name with `&` or `<` made a phone's XML settings file invalid.
   > - ~~Directory~~, ~~email templates~~ (both done 2026-12-22), fax receive, backups.
   > - ~~Restarting a SIP profile from FreeSWITCH (`sofia profile internal restart`) left it stopped on the test stack, because the port was still held. This needs a look before the UI's profile-restart button is trusted.~~ **Fixed (2026-12-25).** FreeSWITCH lists a started profile only once it has bound its ports, tries 3 times 5 seconds apart, then gives up silently, and answers "started successfully" regardless. The restart button and profile saves now stop the profile, wait until it has gone, start it, wait up to 15 seconds for it to appear and start it again if it doesn't (3 starts at most). The restart button reports the outcome. Checked live by holding the profile's port from another process for 9 and 20 seconds, with a double click, and straight after another restart.
9. **Integrations, messaging and speech** — designs: `INTEGRATIONS_DESIGN.md` §10, `MESSAGING_CONNECTORS_DESIGN.md` §6, `SPEECH_PROVIDERS_DESIGN.md` §9. ✔ The two security fixes are done (2026-12-21; details in `INTEGRATIONS_DESIGN.md` §10 step 1). What they were:
   - ✔ Add an egress/SSRF guard to `webhook.call`.
   - Decide whether voicemail is the extension's own phone from the SIP auth identity, not from `Caller-Caller-Id-Number`.

   After that: API keys + `/api/v1` → connectors + event outbox → CDR billing fields → messaging connector registry → voicemail transcription → request feature codes → scheduled calls → remove the old hospitality code.
10. **Beyond parity** (from the UC comparison): a reseller tier and enforced licensing (deferred 2026-12-25; design these alongside step 2 when picked up), SSO/2FA, transcription with AI summaries, QoS reports, CRM screen pops (deferred 2026-12-25), then mobile and desktop clients.
   > **SSO/2FA (2026-12-25): designed** in `SIGN_IN_SECURITY_DESIGN.md`, in steps S1–S5. Sessions that can be revoked come first, then authenticator codes, requiring them, OIDC sign-in, and SSO only.
11. **Docs:** replace `GAP_STATUS.md`/`ROADMAP.md` status claims with this matrix.
   > **Done (2026-12-25).** `ROADMAP.md` is now a short summary that points here; the old `GAP_STATUS.md` and April roadmap moved to `docs/old/` (`GAP_STATUS_2026-04.md`, `ROADMAP_2026-04.md`).
