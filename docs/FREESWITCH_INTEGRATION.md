# CallSign PBX — FreeSWITCH Integration Guide

## Overview

CallSign and FreeSWITCH talk over two channels. Together they replace most of FreeSWITCH's static configuration with what is in the database.

| Channel | Direction | Protocol | Purpose |
|---|---|---|---|
| **XML CURL** | FreeSWITCH → CallSign | HTTP POST | Users, dialplan and module configuration, when FreeSWITCH needs them |
| **CDR** | FreeSWITCH → CallSign | HTTP POST | A record of each finished call |
| **ESL inbound** | CallSign → FreeSWITCH | TCP, port 8021 | Commands and the event stream |
| **ESL outbound** | FreeSWITCH → CallSign | TCP, port 9001 | Calls that CallSign handles itself |

---

## XML CURL Integration

### How It Works

FreeSWITCH's `mod_xml_curl` asks over HTTP where it would otherwise read a static XML file. Each time FreeSWITCH looks up a user, needs a dialplan or loads a module's configuration, it POSTs to the API. The handlers are in `api/handlers/freeswitch`.

### FreeSWITCH Configuration

The file is `install/freeswitch/etc/freeswitch/autoload_configs/xml_curl.conf.xml`. It has one binding per section, all alike:

```xml
<binding name="directory">
  <param name="gateway-url" value="http://127.0.0.1:8080/api/freeswitch/directory" bindings="directory"/>
  <param name="method" value="POST"/>
  <param name="timeout" value="10"/>
  <param name="gateway-credentials" value="freeswitch:REPLACE_WITH_FREESWITCH_API_KEY"/>
  <param name="auth-scheme" value="basic"/>
</binding>
```

### API Endpoint

`POST /api/freeswitch/directory`, `/dialplan` and `/configuration` each answer one section. `/xmlapi` answers them all and is kept for older installs.

**Authentication**: every request to `/api/freeswitch/*` needs HTTP Basic authentication with `FREESWITCH_API_KEY` as the password, including requests from the same machine. The user name isn't checked; `freeswitch` is used by convention. The API doesn't start without the key.

### Request Format

FreeSWITCH sends form data with 100 or more fields. `XMLCurlRequest` in `xmlcurl.go` holds the ones that are used:

| Field | Used In | Description |
|---|---|---|
| `section` | All | `directory`, `dialplan`, `configuration` or `phrases` |
| `key_value` | Configuration | The file asked for, such as `acl.conf` |
| `user`, `domain` | Directory | Who is looked up, and the tenant's domain |
| `action` | Directory | `sip_auth`, `reverse-auth-lookup`, `message-count` and others; all look up the user |
| `purpose` | Directory | `gateways` or `network-list` |
| `profile` | Directory | The SIP profile, when `purpose` is `gateways` |
| `Hunt-Context`, `Hunt-Destination-Number`, … | Dialplan | Where the call is going. `Caller-*` is used when there is no `Hunt-*` |
| `variable_*` | Dialplan | Variables of the call |

### Response Format

```xml
<?xml version="1.0" encoding="UTF-8"?>
<document type="freeswitch/xml">
  <section name="directory">
    <!-- content -->
  </section>
</document>
```

When CallSign has nothing to say it answers "not found", and FreeSWITCH uses its static files:

```xml
<document type="freeswitch/xml">
  <section name="result">
    <result status="not found"/>
  </section>
</document>
```

`phrases` is always answered this way.

---

## Section: Directory (`directory.go`)

### When Called

- A phone registers or places a call, and has to prove who it is
- FreeSWITCH dials `user/<extension>@<domain>`
- A message count is looked up
- A SIP profile starts or is rescanned (`purpose=gateways`): the answer holds the profile's trunks, and every enabled tenant's domain as an alias

### What It Does

1. Finds the **tenant** by the domain. A tenant assigned to another server is refused here.
2. Finds who the `user` is within that tenant:
   - an extension, by its number or number alias
   - a device's own sign-in (`d_…`, `dev_…`)
   - a browser phone's or app's sign-in (`web_…`, `app_…`), if the tenant has the softphone module and the extension may use it
3. Answers with a hash of the credentials (`a1-hash`), not the password, and with the user's parameters and variables.

### Key Variables Set

| Variable | Purpose |
|---|---|
| `domain_name`, `domain_uuid` | The tenant |
| `extension`, `extension_uuid` | The extension |
| `user_context` | Dialplan context of its calls: the tenant's domain |
| `effective_caller_id_name/number` | Caller ID shown to colleagues |
| `outbound_caller_id_name/number` | Caller ID on outside calls |
| `emergency_caller_id_name/number` | Caller ID on emergency calls |
| `toll_allow` | What it may call |
| `call_timeout`, `hold_music`, `call_group`, `pickup_group` | Call settings |
| `forward_all_*`, `forward_busy_*`, `forward_no_answer_*`, `forward_user_not_registered_*` | Forwarding |
| `do_not_disturb`, `follow_me_enabled` | Do not disturb, follow me |

The full list is in `directory.go`.

---

## Section: Dialplan (`dialplan.go`)

### Contexts

| Context | Used By | Contents |
|---|---|---|
| `public` | Calls from trunks | The number that was called, and where it goes |
| The tenant's domain, such as `acme.example.com` | Calls by the tenant's phones, and calls sent on from `public` | Everything that can be dialed in that tenant |

Hand-written dial plans with the context `global` are added to every tenant's context.

### Inbound Route Matching (Public Context)

1. The number that was called is looked up, in the forms carriers send it (with and without `+` or the country code). Numbers with a regular expression come after exact ones.
2. The provider's block list, the tenant's own, and the number's caller rules are applied.
3. The call gets its tenant's variables: `tenant_id`, `domain_name`, `call_direction=inbound`, recording, language, line limit.
4. It is sent to its destination in the tenant's context.

Destinations of every kind (extension, ring group, queue, menu, mailbox, fax box and so on) are resolved in one place, `models.ResolveDestination`; the kinds are in `api/models/destination_registry.go`.

A call that comes in on a tenant's own trunk reaches only that tenant's numbers. Calls to a tenant that is turned off are refused, except for an hour after someone there called an emergency number. When several servers share the load, a call for a tenant on another server is passed on to it.

### Dialplan Order (Tenant Context)

`dialplanParts` in `dialplan.go` builds the context in this order:

1. Number format: what was dialed becomes a full number, by the tenant's country
2. The provider's block list, the check that the tenant is turned on, and the tenant's own blocks for outgoing calls
3. What the caller's class of service allows, and its limit on calls at once
4. Caller ID and language
5. Global dial plans that go first
6. Feature codes, speed dials and lamp keys
7. Mailboxes and fax boxes
8. Time conditions and call flows
9. Ring groups, paging groups, bridges, conferences, queues and IVR menus
10. Outside calls
11. Extensions
12. The tenant's own dial plans, and global ones that go last

The route for an outside call is chosen for each call, by the tenant's routing rules and then the system's routes, and added to the cached dialplan. See [ROUTING_RULES_DESIGN.md](ROUTING_RULES_DESIGN.md).

### Generated Dialplan Structure

Most entries set a few variables, name the module that handles the call, and connect it to CallSign:

```xml
<extension name="ext-1001">
  <condition field="destination_number" expression="^1001$">
    <action application="set" data="callsign_app=callcontrol"/>
    <action application="socket" data="127.0.0.1:9001 async full"/>
  </condition>
</extension>
```

To see the real one, open **Dial Plan Viewer** in a tenant's admin pages.

---

## Section: Configuration (`configuration.go`)

### Handled Configurations

| `key_value` | What It Returns |
|---|---|
| `acl.conf` | Access control lists, with the addresses of trunks |
| `callcenter.conf` | Queues, agents and tiers |
| `conference.conf` | Conference profiles: a default, and one per room |
| `local_stream.conf` | Music on hold |
| `voicemail.conf` | For installs that load `mod_voicemail`. CallSign's voicemail doesn't use it |
| `xml_cdr.conf` | Where to send call records, with the credentials |

Everything else, `sofia.conf` and `event_socket.conf` included, comes from FreeSWITCH's static files.

---

## SIP Profile Management

SIP profiles are kept in the database and written to files, as `sofia.conf` is static and includes `sip_profiles/*.xml`.

1. **At startup**, the profiles `internal` and `external` are created from built-in defaults if they're missing, and every enabled profile is written to `SIP_PROFILES_PATH`. Files there are never read back: change a profile in **System → SIP Profiles**, not on disk.
2. **On a change**, the profile's file is written again. Turning a profile off or deleting it removes its file.
3. **To apply it**, CallSign starts a new profile, stops one that was removed, and restarts a renamed one. Changed settings need a restart of the profile, which ends its calls, so the page asks for that.

`internal` and `external` can't be deleted, nor can a profile that has trunks.

Trunks aren't in the profile's file. FreeSWITCH gets them from the directory (`purpose=gateways`), and a changed trunk is taken down and added again with a rescan, without touching the others.

---

## Section: CDR (`cdr.go`)

`mod_xml_cdr` posts each finished call to `POST /api/freeswitch/cdr`. Its configuration comes from the API (`xml_cdr.conf` above), so there is nothing to set by hand. Records that can't be delivered are kept in `/var/log/freeswitch/xml_cdr`.

### What It Does

1. Parses the record. One that was already stored is accepted and ignored.
2. Finds the tenant from the call's `tenant_id`, or else its domain.
3. Stores it as a `CallRecord` in PostgreSQL, with the call's journey.
4. Finishes what depends on the call: its queue visit, its recording, block counters, emergency alerts, scheduled calls, broadcasts and callbacks.
5. Publishes an event for integrations.

If ClickHouse is enabled, records are copied to it every five minutes, and copied records older than 90 days are removed from PostgreSQL.

---

## ESL — Event Socket Layer

### Inbound Client

`services/esl/client.go` keeps one connection to FreeSWITCH, for commands and events. If it drops, it reconnects for as long as it takes, waiting 1 to 10 seconds between tries, and subscribes again.

- `API(command)` waits for the answer.
- `BgAPI(command)` returns a job's id at once. It is for commands that take long, such as a profile restart.

### Event Processing

`EventProcessor` (`events.go`) reads events from a buffer of 1,000 and hands them to whoever asked for that event with `Processor.On`. Events are dropped when the buffer is full, so handlers must be quick. It also keeps track of calls:

| Event | Effect |
|---|---|
| `CHANNEL_CREATE` | A `CallSession` starts, as `ringing` |
| `CHANNEL_ANSWER` | `answered`, with the time |
| `CHANNEL_BRIDGE` | `bridged`, with the other leg |
| `CHANNEL_HANGUP_COMPLETE` | The session ends, with the hangup cause |

The events subscribed to are listed in `client.go` and `api/main.go`.

### Outbound Modules

All modules share one listener, `ESL_OUTBOUND_ADDR` (default `127.0.0.1:9001`). The dialplan sets `callsign_app` to the module's name before the `socket` action, and the dispatcher (`server.go`) gives the connection to that module:

```
FreeSWITCH ── TCP connect ──► 127.0.0.1:9001
                                  │
                                  ▼
                       Dispatcher reads callsign_app
                                  │
                                  ▼
                       module.Handle(call, event)
                         call.Execute("answer", …)
                         call.Execute("playback", …)
```

Each connection is one call. Build the dialplan actions with `route.SocketActions`, or `route.InCallSocketActions` for a code pressed during a call, rather than writing the address yourself.

### Module Details

Modules are in `api/services/esl/modules` and registered in `api/main.go`.

| Module | `callsign_app` | What it does |
|---|---|---|
| Call control | `callcontrol` | Calls to extensions and ring groups: call handling rules, forwarding, do not disturb, follow me, voicemail when nobody answers |
| Voicemail | `voicemail` | Leaving and checking messages, message lamps, email |
| Queue | `queue` | Waiting callers, with `mod_callcenter`; announcements, callbacks, statistics |
| IVR | `ivr` | Runs the flow drawn in the menu editor |
| Conference | `conference` | PINs, limits and live control of rooms |
| Feature codes | `featurecodes` | Star codes, before and during a call |
| Account codes | `accountcode` | Asks for a code before an outside call |
| Fax | `fax` | Sends and receives faxes |
| Wake | `wake` | Rings a closed app through a push notification |

`blf` is also there, but takes no calls: it answers phones that ask for the state of a lamp key.

---

## Data Flow Diagrams

### Inbound PSTN Call → Extension

```
PSTN ──► SIP trunk ──► FreeSWITCH
                          │
                          ├─ POST /api/freeswitch/dialplan (context=public)
                          │   └─ the number belongs to acme.example.com, goes to 1001
                          │
                          ├─ POST /api/freeswitch/dialplan (context=acme.example.com)
                          │   └─ 1001: callsign_app=callcontrol, socket
                          │
                          └─► Call control module
                                ├─ call handling rules
                                ├─ rings the extension's phones and apps
                                └─ no answer: voicemail, or what the extension says
```

### Extension → Outbound PSTN Call

```
Phone ── INVITE ──► FreeSWITCH
                      │
                      ├─ POST /api/freeswitch/directory (who is it?)
                      │
                      ├─ POST /api/freeswitch/dialplan (context=acme.example.com)
                      │   └─ allowed? which routing rule? which trunks?
                      │
                      └─► Bridge to the trunk
```

### Configuration Change Propagation

```
Admin saves an extension
    │
    ├─ the API updates PostgreSQL
    ├─ the XML cache is flushed
    └─ the next lookup by FreeSWITCH gets the new data
```

FreeSWITCH isn't told to reload for such changes, as it asks each time. Access lists are the exception: FreeSWITCH keeps those, so CallSign sends `reloadacl`.

---

## Cache Management

Answers to XML CURL are kept in the API's memory (`services/xmlcache`):

| Section | Kept for |
|---|---|
| Configuration | 1 hour (`acl.conf` isn't kept) |
| Directory | 5 minutes |
| Dialplan | 30 minutes |

Saving something in the admin pages flushes the cache, so changes apply to the next call. What differs from call to call, such as the route of an outside call, is worked out after the cache.

**Cache endpoints**, with the same authentication as above:

- `GET /api/freeswitch/cache/flush`: everything, one `?key=`, or a `?pattern=` with `*`
- `GET /api/freeswitch/cache/stats`: how many entries are kept, expired and active
