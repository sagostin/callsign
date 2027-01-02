# CallSign PBX — Architecture Documentation

## System Overview

CallSign is a multi-tenant cloud PBX platform built on FreeSWITCH. It has three web portals (user, tenant admin, system admin), a JSON API, and works with FreeSWITCH over the Event Socket Layer (ESL) and XML CURL.

### High-Level Architecture

```
┌──────────────────────────────────────────────────────┐
│                 Caddy (reverse proxy)                │
│            :80/:443, TLS, certificates               │
│  /api/* → API    /sip → FreeSWITCH    /* → UI        │
└───────────┬─────────────────────────┬────────────────┘
            │                         │
   ┌────────▼─────────┐     ┌─────────▼──────────┐
   │  Go API (:8080)  │     │  Vue 3 app (:5173) │
   │  Handlers        │     │  User portal       │
   │  Services        │     │  Tenant admin      │
   │  Workers         │     │  System admin      │
   └───┬───┬───┬──────┘     └────────────────────┘
       │   │   │
       │   │   └─── ESL (inbound + outbound) ◄──► FreeSWITCH
       │   │
       │   └─── XML CURL, call records ◄── FreeSWITCH
       │
  ┌────▼─────────────────────────────────────┐
  │  PostgreSQL        all application data  │
  │  ClickHouse        call records (option) │
  │  Loki              logs (option)         │
  └──────────────────────────────────────────┘
```

### Technology Stack

| Layer | Technology | Purpose |
|---|---|---|
| Reverse Proxy | Caddy 2 | TLS termination, path-based routing |
| Frontend | Vue 3 + Vite | Single-page application |
| Backend | Go 1.25 + Fiber v2 | REST API, WebSocket, ESL services |
| ORM | GORM | Database abstraction and migrations |
| Primary DB | PostgreSQL 15 | All application data |
| Analytics DB | ClickHouse 23.8 | CDR/call analytics (optional) |
| Logging | Loki 2.9 + Grafana 11 | Central logs (optional) |
| Telephony | FreeSWITCH | SIP, media, call processing |
| Auth | JWT (HS256) + sessions in PostgreSQL | Bearer token authentication |

---

## Deployment Topology

`docker-compose.yml` runs every service in **host network mode**, so they reach FreeSWITCH and each other on the loopback address. FreeSWITCH runs on the host, or in a container with the `freeswitch` compose profile.

| Service | Container | Port | Notes |
|---|---|---|---|
| `caddy` | callsign-caddy | 80, 443 | Routes `/api/*` to the API, `/sip` to FreeSWITCH (browser phones), the rest to the UI |
| `ui` | callsign-ui | 5173 | The Vue app, served by Vite |
| `api` | callsign-api | 8080 | The Go binary |
| `freeswitch` | callsign-freeswitch | 5060, 5080, 8021… | Optional, built from source |
| `postgres` | callsign-postgres | 5432 | Persistent volume |
| `clickhouse` | callsign-clickhouse | 9000, 8123 | Call records for analytics (optional) |
| `loki` | callsign-loki | 3100 | Logs |
| `grafana` | callsign-grafana | 3000 | Dashboards |

The API and FreeSWITCH share directories for configuration, sounds and recordings; see the volumes in `docker-compose.yml`. What the API keeps for itself is in `/var/lib/callsign`.

Several servers can work together, as a [standby pair](guides/STANDBY.md) or [sharing the load](guides/SHARED_LOAD.md).

---

## Backend Architecture

The backend is a Go application located in `api/`. Source code layout:

```
api/
├── main.go              # Startup; the restore and takeover commands are beside it
├── config/              # Settings from the environment (Config struct)
├── database/            # Connecting to PostgreSQL
├── router/
│   ├── router.go        # Every route
│   └── admin_areas.go   # Which area of a permission group each tenant route is in
├── handlers/            # Request handlers, by feature
│   ├── handlers.go      # The Handler struct and shared dependencies
│   └── freeswitch/      # XML CURL and call records
├── middleware/          # Sign-in, sessions, tenant, API keys, permission groups,
│                        # audit, CORS, rate limits
├── models/              # GORM models, and the rules that go with them
│   └── base.go          # AutoMigrate: the list of every table
├── services/            # See "Service Layer Details"
└── utils/               # Pagination, responses, outgoing requests, OIDC, TOTP
```

### Startup Sequence (`main.go`)

1. **Environment**: load `.env`, read it into `config.Config` and check it. A missing or weak secret stops the API here.
2. **Commands**: `restore`, `takeover` and `takeover-database` run and exit.
3. **Logging**, optionally to Loki.
4. **Database**: connect. A standby server waits here until it takes over.
5. **Migrations and seeds**: `AutoMigrate`, data migrations, then the first system admin, tenant profiles, outbound routes and device templates, where there are none.
6. **SIP profiles**: create the default ones if missing, and write all to disk.
7. **ESL**: register the call handling modules and connect to FreeSWITCH. The API starts without FreeSWITCH and keeps trying.
8. **Services**: speech, email, ClickHouse, recording retention.
9. **Router**: the Fiber app, all routes, and the WebSocket hub.
10. **Workers**: backups, alerts, fax mailboxes, scheduled calls, broadcasts, callbacks, trunks, number lists, events, push, transcription and others.
11. **Listen**. On shutdown, faxes under way get time to finish.

### Authentication & Authorization

The system uses JWT tokens (HS256) with role-based access control. Three roles exist:

| Role | Scope | Token Source |
|---|---|---|
| `system_admin` | Global — full access to all tenants and system config | Admin login |
| `tenant_admin` | Single tenant — manage extensions, routing, devices, etc. | Admin login |
| `user` | Single extension — softphone, voicemail, contacts | Extension login |

**JWT Claims** include: `user_id`, `username`, `email`, `role`, `tenant_id` (optional), `extension_id` (optional) and `sid`, the session.

A token lasts 15 minutes and is renewed while its session in the database lives. Ending the session signs the person out. Two-step sign-in and, for admins, single sign-on can be added; see [SIGN_IN_SECURITY_DESIGN.md](SIGN_IN_SECURITY_DESIGN.md).

**Middleware chain for protected routes:**
1. `RequireAuth()` — Validates the token and its session
2. `AuditMiddleware()` — Logs write operations to audit trail
3. `RequireTenant()` — Resolves tenant context (from JWT or `X-Tenant-ID` header for system admins)
4. Role-specific: `RequireSystemAdmin()`, `RequireTenantAdmin()`
5. `LimitAdmins(...)` — For tenant admins in a permission group: whether their group opens the route's area (`router/admin_areas.go`)

### Route Groups

Routes are in `router.go`, and are described in [API_REFERENCE.md](API_REFERENCE.md):

| Group | Prefix | Auth | Description |
|---|---|---|---|
| Public | `/api/auth/*`, `/api/health`, … | None, or a token in the link | Signing in, health, downloads by link |
| Integrations | `/api/v1/*` | API key with scopes | The API for other systems; documented at `/api/v1/openapi.json` |
| FreeSWITCH | `/api/freeswitch/*` | `FREESWITCH_API_KEY` (HTTP Basic) | XML CURL, call records |
| Internal | `/api/internal/*` | `X-Internal-Key` header | fail2ban reporting |
| Webhooks | `/api/webhooks/*` | The provider's signature | Texts and delivery reports |
| Phones | `/api/provision/*`, `/api/firmware/*` | Secret or random ID in the URL | Phone settings and firmware |
| Tenant | `/api/extensions/*`, `/api/queues/*`, … | JWT + tenant | A tenant's own things. Most need a tenant admin |
| Portal | `/api/user/*`, `/api/extension/portal/*` | JWT | What belongs to the person signed in |
| System admin | `/api/system/*` | JWT + `system_admin` role | Tenants, trunks, SIP profiles, etc. |

### Data Models

All models use GORM with PostgreSQL. The full list is in `AutoMigrate` in `models/base.go`. The main ones:

- **Core**: `User`, `Tenant`, `TenantProfile`, `PermissionGroup`
- **Extensions**: `Extension`, `ExtensionProfile`, `ClassOfService`, `CallHandlingRule`
- **SIP**: `SIPProfile`, `SIPProfileSetting`, `Gateway`, `ACL`, `ACLNode`
- **Routing**: `Destination` (a phone number and where it goes), `SystemNumber`, `DefaultOutboundRoute`, `Dialplan`, `CallBlock`
- **Call features**: `VoicemailBox`, `Queue`, `QueueAgent`, `Conference`, `RingGroup`, `FeatureCode`, `CallFlow`, `TimeCondition`, `HolidayList`, `IVRMenu`, `SpeedDialGroup`, `BroadcastCampaign`
- **Devices**: `Device`, `DeviceLine`, `DeviceTemplate`, `DeviceProfile`, `Firmware`, `ClientRegistration`
- **Messaging and fax**: `Conversation`, `Message`, `MessagingProvider`, `MessagingNumber`, `FaxBox`, `FaxEndpoint`, `FaxJob`
- **Records**: `CallRecord`, `CallEvent`, `CallRecording`, `AuditLog`, `BannedIP`

Tenant-scoped models have a `TenantID` field, and every query on them must filter by it.

---

## Frontend Architecture

The frontend is a Vue 3 Single-Page Application built with Vite, located in `ui/`. It does not use a component library — all components are custom-built.

The structure, pages and conventions are in [FRONTEND.md](FRONTEND.md).

### Three Portals

| Portal | Path Prefix | Layout | Target User |
|---|---|---|---|
| **User Portal** | `/` (root) | `UserLayout.vue` | End users / extensions |
| **Tenant Admin** | `/t/<tenant id>/admin` | `LayoutShell.vue` | Tenant administrators |
| **System Admin** | `/system` | `LayoutShell.vue` | Platform operators |

### API Client (`services/api.js`)

The API client uses Axios with interceptors:

- **Request interceptor**: Attaches the `Authorization: Bearer <token>` header, and on tenant pages `X-Tenant-ID`.
- **Response interceptor**: Auto-unwraps the `{ data: [...] }` envelope returned by Go handlers; guards against `null` (Go nil slices serialize as JSON `null`); handles 401 with token refresh.

The file exports one named module per area (`extensionsAPI`, `systemAPI`, `faxAPI` and so on), with a method for each backend route it uses.

### Real-Time Communication

- **Notifications** (`/api/ws/notifications`, `handlers/notification_ws.go`): the socket CallSign's own pages use, such as the texting inbox and live transcripts.
- **WebSocket hub** (`/api/ws`, `services/websocket/hub.go`): a tenant's live events: calls, presence, conferences, queues, texts, voicemail, registrations. The pages don't connect to it.
- **SIP Service** (`services/sipService.js`): WebRTC softphone client using SIP.js.
- **Phone** (`services/phone.js`): the portal's one instance of it, for every page: which window has it, reconnecting, ringing and notifications. `UserLayout.vue` starts and stops it.
- **App** (`services/appInstall.js`, `public/manifest.webmanifest`, `public/sw.js`): installing the portal, and its notifications. The service worker keeps no pages, so an update shows at once.

---

## FreeSWITCH Integration

The details are in [FREESWITCH_INTEGRATION.md](FREESWITCH_INTEGRATION.md). There are two channels:

### 1. XML CURL (FreeSWITCH → CallSign)

FreeSWITCH's `mod_xml_curl` asks the API for users, dialplans and module configuration when it needs them, and `mod_xml_cdr` posts each finished call.

```
FreeSWITCH
    │
    POST /api/freeswitch/{section}
    │
    ├── directory      who a phone is, and a SIP profile's trunks
    ├── dialplan       where a call goes
    ├── configuration  acl.conf, callcenter.conf, conference.conf, local_stream.conf, …
    └── cdr            call records
```

Every request needs `FREESWITCH_API_KEY`. Answers are kept in memory for a while (`services/xmlcache/`), and the cache is flushed when something is saved.

SIP profiles are kept in the database and written to XML files for FreeSWITCH (`sip_profile_importer.go`, `sip_profile_writer.go`). They are never read back from disk.

---

### 2. Event Socket Layer — ESL (CallSign → FreeSWITCH)

The ESL service provides bidirectional communication with FreeSWITCH. It uses the `go-eventsocket` library and supports both **inbound** (API sends commands to FS) and **outbound** (FS connects to API for call handling) modes.

#### ESL Architecture

```
                  ┌─────────────────────────────┐
                  │   ESL Manager (manager.go)  │
                  │                             │
 API / BgAPI ───► │  Inbound client (client.go) │ ◄──► FreeSWITCH (:8021)
                  │             │               │
                  │  Event processor (events.go)│ ───► sessions, WebSocket hub
                  │                             │
                  │  Dispatcher (server.go)     │ ◄─── FreeSWITCH connects, a call each
                  └──────────────┬──────────────┘      (ESL_OUTBOUND_ADDR, :9001)
                                 │ callsign_app
        ┌───────────┬────────────┼────────────┬────────────┐
   callcontrol  voicemail      queue         ivr       conference …
```

#### Components

**Client** (`client.go`): Maintains a persistent inbound ESL connection to FreeSWITCH on port 8021.
- Sends synchronous API commands (`api <command>`) and background commands (`bgapi <command>`)
- Subscribes to call, recording, presence and `CUSTOM` events (the list is in `client.go`; `main.go` adds more)
- Reconnects for as long as it takes, waiting 1 to 10 seconds between tries
- Keeps up to 1,000 events waiting; more are dropped

**Event Processor** (`events.go`): Consumes events from the client's channel and dispatches them to registered handlers. Default handlers track call sessions:
- `CHANNEL_CREATE` → Creates new `CallSession` with A-leg
- `CHANNEL_ANSWER` → Updates answer timestamp
- `CHANNEL_BRIDGE` → Registers B-leg, sets state to bridged
- `CHANNEL_HANGUP_COMPLETE` → Records hangup cause, removes session

**Session Manager** (`session.go`): Tracks active calls as `CallSession` objects with A-leg and B-leg `ChannelState`. Sessions are keyed by A-leg UUID with a reverse index for B-leg lookup. States: `initiating → ringing → early → answered → bridged → held → transferring → hangup`.

**Module Registry** (`service.go`): All call handling modules implement the `Service` interface:

```go
type Service interface {
    Name() string
    Init(manager *Manager) error
    Handle(call *Call, info *eventsocket.Event)
    Shutdown()
}
```

All modules share **one** outbound ESL listener (`ESL_OUTBOUND_ADDR`, default `127.0.0.1:9001`). The dialplan picks the module by setting the `callsign_app` channel variable before the socket application:

```xml
<action application="set" data="callsign_app=queue"/>
<action application="socket" data="127.0.0.1:9001 async full"/>
```

The dispatcher sends `connect`, reads `callsign_app` from the reply and calls that module's `Handle` with the reply. Generate these two actions with `route.SocketActions(...)` (`services/esl/route`) rather than writing the address by hand. If `callsign_app` is missing, the module is inferred from other channel variables (`ring_group_uuid`, `feature_code_uuid`, `conference_uuid`, `queue_name`, `vmain`), falling back to `callcontrol`. On startup, stored dialplans that still use the old per-module loopback addresses (`127.0.0.N:9001`) are rewritten automatically.

go-eventsocket re-cases header keys, so read channel variables as `Variable_<name>` and headers as e.g. `Unique-Id`, `Caller-Caller-Id-Number` — `ev.Get("variable_x")` or `ev.Get("Unique-ID")` returns an empty string.

**Registered Modules** (`callsign_app` value):

| Module | Purpose |
|---|---|
| `callcontrol` | Calls to extensions and ring groups, with their call handling |
| `voicemail` | Leaving and checking messages, message lamps |
| `queue` | Queues, with `mod_callcenter` |
| `ivr` | Runs the flows drawn in the IVR editor |
| `conference` | Conference rooms with live control |
| `featurecodes` | Star codes, and the calls that play a message (reminders, broadcasts) |
| `accountcode` | Asks for a code before an outside call |
| `fax` | Sends and receives faxes |
| `wake` | Rings apps that are closed |

BLF is not a socket module: it handles `PRESENCE_PROBE` events from the inbound ESL connection.

**Manager Convenience Methods** (`manager.go`):
- `API(command)` — Send synchronous ESL command
- `BgAPI(command)` — Send async ESL command (for long-running operations like `sofia profile restart`)
- `ReloadXML()` — Reload FreeSWITCH's static XML
- `SofiaRescan(profile)` — Rescan profile for new gateways
- `SofiaRestart(profile)` — Restart SIP profile (async to avoid blocking)
- `CallcenterReload()` — Reload mod_callcenter config
- `ReloadACL()` — Reload access control lists
- `NotifyCallEvent()` — Broadcast call events via WebSocket hub

---

### Integration Flow — Inbound Call Example

```
1. A call arrives from a trunk
2. FreeSWITCH → POST /api/freeswitch/dialplan (context public)
   → the number's tenant, its variables, and where it goes
3. FreeSWITCH → POST /api/freeswitch/dialplan (context: the tenant's domain)
   → the entry for that destination: callsign_app, and the socket
4. FreeSWITCH connects to 127.0.0.1:9001; the dispatcher picks the module
5. Call Control:
   - finds the extension and its call handling rules
   - rings its phones and apps, and bridges the one that answers
   - with no answer, goes on to voicemail or what the extension says
6. Events come back through the inbound client; the processor updates the
   session, and the WebSocket hub tells who is connected
7. At the end FreeSWITCH posts the call record
```

---

## Service Layer Details

Each folder in `api/services` has one job; most say which in a package comment. The larger ones:

### CDR Service (`services/cdr/`)
- **ClickHouseClient**: Connects to ClickHouse for analytical CDR storage
- **SyncJob**: Periodically syncs CDRs from PostgreSQL → ClickHouse (every 5 minutes)
- Automatic cleanup of synced records older than 90 days from PostgreSQL

### Email Service (`services/email/`)
- Email over SMTP: voicemail, faxes, missed calls, alerts, password resets
- The system's server is used when there is one, otherwise the tenant's own (`tenant.go`)

### Push Service (`services/push/`)

- Shows calls on devices whose app is closed: Web Push (RFC 8291 encryption, VAPID signatures), with no outside account
- The server's key pair is made at first use and kept sealed in `push_keys`; a subscription belongs to one softphone sign-in and one session (`push_subscriptions`), and goes with either
- The `wake` ESL module rings them. `models.WakeLegs` adds a leg for each to an extension's dial string, so calls, ring groups and queues all work. The leg only rings: it sends the push, waits for the app to sign in, then bridges to it
- The app knows the call by its `X-Callsign-Wake` header, and answers if that's what was tapped

### Encryption Service (`services/encryption/`)
- AES-based data-at-rest encryption for sensitive fields (such as connector keys and mailbox passwords)
- Key derivation from `ENCRYPTION_KEY` and `ENCRYPTION_SALT` environment variables

### Fax Service (`services/fax/`)
- FreeSWITCH sends and receives the fax, through the `fax` ESL module; these packages do the rest
- `policy` decides how a call negotiates (T.38 or audio, speed) and learns from failures
- `render` turns documents into fax pages, `outbox` sends and tries again, `delivery` passes received faxes on, `emailfax` reads fax mailboxes, `retention` removes old ones

### Messaging Service (`services/messaging/`)
- Connectors (`MessagingProvider`) with an adapter per kind in `connectors.go`; see [MESSAGING_CONNECTORS_DESIGN.md](MESSAGING_CONNECTORS_DESIGN.md)
- A queue with retries, delivery reports, opt-outs, and pictures resized for carriers with FFmpeg
- New texts reach the inbox over `/api/ws/notifications`

### TTS Service (`services/tts/`)
- Reads text to callers in the tenant's voice, or a menu step's: menus, phone codes, reminder calls, broadcasts
- Keeps a speech provider's audio in `TTS_CACHE_PATH`, which FreeSWITCH must also see; made when a menu is saved, removed after 60 days unused
- FreeSWITCH's built-in voice speaks when the provider is slow or fails
- Phrases (`models/phrase.go`, `services/esl/phrase.go`) become one `file_string://` list for each call, with values read by FreeSWITCH's `say_string` in the call's language

### WebSocket Hub (`services/websocket/`)
- Sends events to what is connected, each tenant's to its own people
- The event types are in `hub.go`

### XML Cache (`services/xmlcache/`)
- In-memory cache for FreeSWITCH XML CURL responses
- Pattern-based cache invalidation
- A time to live per section (`CacheTTL` in `handlers/freeswitch/xmlcurl.go`)

---

## Configuration Reference

All configuration is via environment variables. `config/config.go` reads them, and `.env.example` explains them. Key groups:

| Category | Variables | Notes |
|---|---|---|
| Server | `API_HOST`, `API_PORT` | `0.0.0.0:8080`; `127.0.0.1` in `docker-compose.yml` |
| Database | `POSTGRES_HOST`, `POSTGRES_PORT`, `POSTGRES_USER`, `POSTGRES_PASSWORD`, `POSTGRES_DB` | Required |
| Secrets | `JWT_SECRET`, `INTERNAL_API_KEY` | `JWT_SECRET` is required, 32 characters or more |
| FreeSWITCH | `FREESWITCH_HOST`, `FREESWITCH_ESL_PORT`, `FREESWITCH_ESL_PASSWORD`, `FREESWITCH_API_KEY` | `FREESWITCH_API_KEY` is required, 16 characters or more. ESL default: `127.0.0.1:8021` |
| Outbound ESL | `ESL_OUTBOUND_ADDR` | Shared listener for all call-handling modules (default `127.0.0.1:9001`) |
| ClickHouse | `CLICKHOUSE_ENABLED`, `CLICKHOUSE_HOST`, `CLICKHOUSE_PORT` | Optional analytics |
| Logging | `LOG_LEVEL`, `LOG_FORMAT`, `LOKI_ENABLED`, `LOKI_URL` | Loki optional |
| Storage | `MEDIA_PATH`, `FIRMWARE_PATH`, `PROVISIONING_PATH`, `SIP_PROFILES_PATH` | FreeSWITCH shared paths |
| Backups | `BACKUP_PATH` | System backups (default `/var/lib/callsign/backups`; `BACKUP_DESIGN.md`) |
| Encryption | `ENCRYPTION_KEY`, `ENCRYPTION_SALT` | Required for data-at-rest encryption |
| Messaging | `TELNYX_API_KEY`, `TELNYX_MESSAGING_PROFILE_ID`, `TELNYX_PUBLIC_KEY` | Only for a system Telnyx connector that has no key of its own. Others are set up in **System → Messaging** |
| Several servers | `SERVER_NAME`, `PEER_ADDRESS`, `SERVER_ADDRESS` | [STANDBY.md](guides/STANDBY.md), [SHARED_LOAD.md](guides/SHARED_LOAD.md) |
| Web | `PUBLIC_URL`, `TRUSTED_PROXIES`, `CORS_ORIGINS` | The site's address, and which proxies to believe |

---

## IVR Visual Flow Editor

### Overview

IVR menus are drawn as a flow: steps on a canvas, joined by lines. The editor is in `ui/src/components/flow/`.

### Node Types

The editor's list is `ivrNodes.js`; the engine and `models/ivr_flow.go` have to know the same types.

| Category | Node Type | Description |
|---|---|---|
| Start | `ivr_start` | Where the call comes in |
| Input | `gather` | A menu: plays a prompt and waits for keys. An output for each option, and for no input and wrong input |
| Input | `speech` | Speech recognition. Not offered for new menus, as FreeSWITCH needs a module for it; saved flows keep it |
| Audio | `play_audio`, `play_tts`, `say_digits` | Play a recording or phrase, read text, say a value (digits in the recorded numbers, or a voice whose ten digits are made once) |
| Logic | `time_condition`, `condition` | Branch by schedule, or by a variable |
| Logic | `set_variable`, `web_request`, `send_sms` | Set a variable, ask another system, send a text |
| Destinations | `transfer` | Go to any kind of destination |
| Destinations | `extension`, `ring_group`, `queue`, `ivr_menu`, `voicemail`, `external` | Go to one of that kind |
| Destinations | `hangup` | End the call |

### Components

| Component | File | Purpose |
|---|---|---|
| Node Palette | `flow/NodePalette.vue` | Draggable node library organized by category |
| Flow Canvas | `flow/FlowCanvas.vue` | SVG-based connection editor with zoom/pan |
| Flow Node | `flow/FlowNode.vue` | Configurable node with modal editor |
| IVR Form | `views/admin/IVRMenuForm.vue` | Full editor page integrating palette + canvas + properties |

### Flow Data Model

Flows are stored in `IVRMenu.FlowData` as JSONB:

```go
type IVRFlowData struct {
    Nodes       []IVRFlowNode       // Visual nodes with position
    Connections []IVRFlowConnection // Directed edges with output ports
}

type IVRFlowNode struct {
    ID     string                 // Unique node ID
    Type   string                 // Node type (see above)
    Label  string                 // Display name
    X, Y   float64                // Canvas position
    Config map[string]interface{} // Node-specific settings
}

type IVRFlowConnection struct {
    ID           string // Unique connection ID
    SourceID     string // Source node ID
    TargetID     string // Target node ID
    SourceOutput string // Output port name (opt_<keys>, timeout, next, etc.)
    Label        string // Optional display label
}
```

### Backend Execution

The IVR service (`api/services/esl/modules/ivr/service.go`) executes flows by:
1. Loading `IVRFlowData` from the menu record
2. Building a node map and adjacency list from connections
3. Walking the graph, executing each node via ESL commands
4. Branching based on output ports (an option, timeout or invalid for gather, true/false for conditions)

Menus saved before flows existed are turned into flows at startup (`MigrateIVRMenusToFlows`).

---

## Extension Management

### Features
- Full CRUD operations for extensions
- Extension profiles and classes of service
- Call forwarding (always, busy, no-answer, unregistered)
- Do Not Disturb (DND)
- FindMe/FollowMe simultaneous ringing
- Voicemail with auto-setup on extension creation
- DID assignment via Phone Numbers tab
- Ring strategy: all devices at once, or in order

### API Endpoints
- `GET/POST /api/extensions` - List/Create
- `GET/PUT/DELETE /api/extensions/:ext` - Get/Update/Delete, by extension number
- `/api/extensions/:ext/call-rules` - Call handling rules
- The rest is in [API_REFERENCE.md](API_REFERENCE.md#extensions)

### Frontend Components
- `Extensions.vue` - List view with search/filter
- `ExtensionDetail.vue` - Full editing with tabs:
  - General, Call Handling, Voicemail, Devices & apps, Phone Numbers

---

## Ring Groups (Hunt Groups)

### Ring Strategies
- **Ring All** (`simultaneous`) - Every member at once
- **Sequential** (`sequence`) - One at a time, in order
- **Random** (`random`) - One at a time, in random order
- **Enterprise** (`enterprise`) - Every member at once, each with its own timeout
- **Rollover** (`rollover`) - In order, moving on when one fails or times out
- **Round Robin** (`round-robin`) - One at a time, starting with a different member each call

### Features
- Timeout destination configuration
- Skip busy members option
- Members: extensions and outside numbers
- Call screening
- Distinctive ring/caller ID prefix

### API Endpoints
- `GET/POST /api/ring-groups` - List/Create
- `GET/PUT/DELETE /api/ring-groups/:id` - The members are saved with the group

---

## Broadcast Campaigns

`services/broadcast/worker.go` looks at campaigns every 3 seconds. All state is in the database (`broadcast_campaigns`, `broadcast_recipients`, `broadcast_opt_outs`), so a restart or pause carries on where it stopped.

- A scheduled campaign starts at its time. If the API was down for more than an hour, it pauses and says so instead.
- Each running campaign gets new calls up to its limit, inside its calling hours. A call counts against the limit until its call record arrives.
- Outside numbers go through `models.PickOutboundRoute` (routes, call blocks, call classes). The second gateway is tried only when the first couldn't place the call. Extensions are rung directly.
- The answered call goes to the feature code module, which plays the message and offers the opt-out.
- Busy, no answer and line faults are tried again if the campaign allows it. Declined calls, dead numbers and calls whose result was lost are not.
- Five line faults in a row pause the campaign, with the reason in `note`.

---

## Queue Callbacks

`services/queuecallback/worker.go` looks at `queue_callbacks` every 3 seconds. All state is in the database, so any number of API servers can run it.

- `pending` → `calling` → `connected` → `completed`, `failed` or `expired`. `next_at` is the next try, or when a try nothing was heard of is written off.
- A try is claimed under a lock on the tenant, one per free agent, before the call is placed. Callers already waiting count against the free agents.
- The answered call goes to the queue module, which joins it to the queue ahead of callers who asked later.
- The call record settles the try (`queuecallback.Ended`). A try with no record in time is failed, not rung again.
