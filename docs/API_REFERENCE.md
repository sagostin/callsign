# CallSign PBX — Backend API Reference

## Overview

The CallSign API is a RESTful JSON service built with Go and the **Fiber v2** framework. All endpoints live under the `/api` prefix. Responses use a consistent `{ "data": ... }` envelope for list/get operations and `{ "error": "..." }` for errors.

Every route is in `api/router/router.go`. In the tables, **CRUD** means GET and POST on the list, and PUT and DELETE (mostly GET too) on one item. `[/:id]` is the part for one item.

These routes serve CallSign's own pages and can change. Other systems use [`/api/v1`](#public-api).

---

## Authentication Endpoints

| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/api/auth/login` | Public | User login (username + password + domain) |
| POST | `/api/auth/admin/login` | Public | Admin login (for tenant_admin and system_admin) |
| POST | `/api/auth/extension/login` | Public | Extension-based login (extension + password + domain) |
| POST | `/api/auth/password/reset` | Public | Ask for a password reset email |
| GET | `/api/auth/me` | JWT | Get current user profile |
| GET | `/api/auth/password/reset` | Public | `available`: whether this server can email reset links |
| POST | `/api/auth/password/reset/confirm` | Public | Set a new password: `token` from the email's link, and `password` |
| PUT | `/api/auth/password` | JWT | Change password |
| POST | `/api/auth/logout` | JWT | Logout |
| POST | `/api/auth/refresh` | The current token, even expired | A new token, while the session lives |
| POST | `/api/auth/mfa/verify` | Public | Second step of signing in: `challenge` and `code` |
| GET | `/api/auth/mfa` | JWT | The caller's two-step sign-in |
| POST | `/api/auth/mfa/totp`, `/api/auth/mfa/totp/:id/confirm` | JWT | Set up an authenticator app, and confirm it with a code |
| POST | `/api/auth/mfa/recovery-codes` | JWT | New recovery codes; the old ones stop working |
| POST | `/api/auth/mfa/off` | JWT | Turn two-step sign-in off |
| GET | `/api/auth/sessions` | JWT | Where the caller is signed in |
| DELETE | `/api/auth/sessions/:id` | JWT | End one |
| POST | `/api/auth/sessions/end-others` | JWT | End all but this one |
| GET | `/api/auth/sso/options` | Public | Single sign-on buttons for the admin sign-in page |
| GET | `/api/auth/sso/:id/start`, `/api/auth/sso/callback` | Public | To the provider, and back |
| POST | `/api/auth/sso/exchange` | Public | Trade the callback's one-time code for a session |

### Other Public Endpoints

| Method | Path | Description |
|---|---|---|
| GET | `/api/health` | Whether this server works. A waiting standby answers 503 |
| GET | `/api/tls/allowed` | For the web proxy on the same server: whether to get a certificate for `?domain=` |
| GET | `/api/backups/download/:token`, `/api/tenant-exports/download/:token` | Download a backup or tenant export, by a link that lasts a few minutes |
| GET | `/api/fax/documents/:token` | A fax document, by the link in a webhook |
| GET | `/api/live-media/:token` | WebSocket FreeSWITCH sends a call's audio to, for live transcription |

---

## Tenant-Scoped Endpoints

All tenant-scoped endpoints require a valid JWT token. Tenant context is determined from the JWT claims (`tenant_id`) or the `X-Tenant-ID` header (for system admins operating on a specific tenant).

### Extensions

| Method | Path | Description |
|---|---|---|
| GET | `/api/extensions` | List extensions (with pagination) |
| POST | `/api/extensions` | Create extension |
| POST | `/api/extensions/import/check` | What importing a CSV file would do, line by line, without saving: `secret_text` is the file. The answer has each line's `action` (`add`, `phone`, `same`) and `problems`, and the totals |
| POST | `/api/extensions/import` | Add the extensions and phones in a CSV file (`secret_text`). 409 with the same answer as the check, and nothing saved, if any line has a problem. Adding phones needs access to devices |
| GET | `/api/extensions/status` | Presence, the note its user set, signed-in softphones and phones of every extension, by ID; `?last_call=1` adds the last call |
| GET | `/api/extensions/:ext` | Get extension details |
| PUT | `/api/extensions/:ext` | Update extension. `max_calls` and `max_phones` are its limits, here and when creating one: null for its profile's, 0 for none. `allowed_addresses` is a list of IP addresses and ranges, separated by commas, that its phones may sign in and call from: empty for its profile's, `any` for everywhere |
| DELETE | `/api/extensions/:ext` | Delete extension |
| GET | `/api/extensions/:ext/status` | Get extension registration status |
| GET | `/api/extensions/:ext/call-handling` | Everything that decides the extension's calls, as one list: at each point (`any_call`, `on_phone`, `no_answer`, `offline`, `dnd`) the rows tried in order, and where each comes from |
| POST | `/api/extensions/:ext/call-handling/try` | What a call would do, without ringing anything: `caller`, `name`, `called`, `at` (`2026-12-29T20:00`, in the tenant's time zone; now if empty) and `goes` (`answered`, `no_answer`, `on_phone`, `offline`, `dnd`). Each row says whether it `runs`, `why` not, and the steps `tried` |
| GET | `/api/call-handling/choices` | What a rule can name: time conditions, number lists, holiday lists, the tenant's numbers and `greetings`. `?extension=<id>` adds the greetings that extension's user made |
| GET | `/api/extensions/:ext/call-rules` | List call handling rules |
| POST | `/api/extensions/:ext/call-rules` | Create call handling rule. With `"action_type": "steps"`, `steps` lists what to do in order: `{"do": "ring"\|"numbers"\|"send"\|"voicemail"\|"refuse"\|"end"}` with `to`, `timeout`, `devices`, `numbers`, `in_turn`, `reason`, and for voicemail `greeting` (`recording:<id>`, `greeting:<id>` or `standard`; left out, the mailbox's own). `conditions` are `{"type", "op", "value"}`; besides the caller, time, day and date, `type` can be `time_condition`, `number_list` or `holiday_list` (an id), `called_number`, `contact` (`op` `in`/`not_in`, `value` `any`, `shared` or `own`) or `availability` (`op` `free`, `not_free`, `on_call`, `offline`, `dnd`, `away` or `busy`, `value` an extension number or `own`) |
| PUT | `/api/extensions/:ext/call-rules/:ruleId` | Update call handling rule. Fields left out keep their value |
| DELETE | `/api/extensions/:ext/call-rules/:ruleId` | Delete call handling rule |
| POST | `/api/extensions/:ext/call-rules/reorder` | Reorder call handling rules |
| GET | `/api/extensions/:ext/endpoints` | Everything that rings for the extension: phones, device lines, softphones and apps, and whether each is signed in |
| POST | `/api/extensions/:ext/device-lines` | Add the extension to a device as a new line: `device_id`, `label`, `line_type`. On a gateway, `port` picks the port; without it, the first free one. 409 if it's in use or none is free |
| PUT | `/api/extensions/:ext/device-lines/:lineId` | Change its line there: `port` (gateways), `config_additions` |
| PUT | `/api/extensions/:ext/device-configs` | Replace the settings it adds by type of device: `[{"manufacturer": "Grandstream", "model": "", "additions": "name = value"}]`. An empty model is all of the maker's, an empty manufacturer any device |
| DELETE | `/api/extensions/:ext/device-lines/:lineId` | Take it off |
| POST | `/api/extensions/:ext/mfa/reset` | Remove the portal's two-step sign-in and sign the person out everywhere |

### Extension Profiles

| Method | Path | Description |
|---|---|---|
| GET | `/api/extension-profiles` | List extension profiles |
| POST | `/api/extension-profiles` | Create profile |
| GET | `/api/extension-profiles/:id` | Get profile |
| PUT | `/api/extension-profiles/:id` | Update profile; what isn't sent stays as it is. `class_of_service_id` (null: left to the extension) and `tags` decide calls out. `outbound_caller_id_name`, `outbound_caller_id_number`, `emergency_caller_id_number`, `location_id`, `account_code`, `ring_tone`, `call_group`, `pickup_group`, `max_calls`, `max_phones` (limits; null: not set) and `allowed_addresses` are for extensions that have none of their own. `permissions.voicemail` (true, false or null) turns voicemail on or off for all of them. `settings` holds inherited settings by name, such as `{"voicemail.email_notify": false}`; null clears one |
| GET | `/api/extension-profiles/:id/settings` | The inherited settings a profile can set, with its values and what applies without them |
| POST | `/api/extension-profiles/:id/duplicate` | Copy a profile with its call handling rules |
| DELETE | `/api/extension-profiles/:id` | Delete profile |
| GET/POST/PUT/DELETE | `/api/extension-profiles/:id/call-rules[/:ruleId]` | Profile call handling rules |
| POST | `/api/extension-profiles/:id/call-rules/reorder` | Reorder them |

### Devices

| Method | Path | Description |
|---|---|---|
| GET | `/api/devices` | List devices |
| POST | `/api/devices` | Create device. `ports` makes it a gateway: each line's `line_number` is then its port. `config_additions` and `port_additions` are extra settings for the whole device and for each port or line; a line has `config_additions` of its own |
| POST | `/api/devices/preview` | The settings file a device would be given, with passwords hidden. Takes what saving a device takes; saves nothing. Gives `config`, `template`, and `added`, each extra setting with where it came from |
| GET | `/api/devices/status` | Which phones are signed in. For a gateway, `signed_in` lists the extensions whose ports are |
| GET | `/api/devices/:id` | Get device |
| PUT | `/api/devices/:id` | Update device |
| DELETE | `/api/devices/:id` | Delete device |
| POST | `/api/devices/:id/assign-user` | Assign device to user |
| POST | `/api/devices/:id/assign-profile` | Assign device to profile |
| POST | `/api/devices/:id/reprovision` | Trigger reprovisioning |
| POST | `/api/devices/:id/reboot` | Ask the phone to restart |
| PUT | `/api/devices/:id/lines` | Update device line configuration |
| POST | `/api/devices/:mac/hangup` | Hangup active call on device |
| POST | `/api/devices/:mac/transfer` | Send whoever the phone is talking to on to `destination` and end its call |
| POST | `/api/devices/:mac/hold` | Hold/unhold call on device |
| POST | `/api/devices/:mac/dial` | Initiate call from device |
| GET | `/api/devices/:mac/call-status` | Get device call status |

### Device Profiles & Templates

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/device-profiles[/:id]` | Tenant-level device profiles. `keys` is the ordered list every phone in the profile gets after its own: `{"line_type": "blf", "blf_extension": "102", "label": "Sam"}` or `{"line_type": "speed_dial", "speed_dial": "5551234"}`. `blf_extension` may also be `park+*5701`, `flow+*30`, `dnd+102` or `forward+102`; `dnd+` and `forward+` alone mean the phone's own extension. Sending `keys` replaces the list. `config_additions` and `port_additions` are as on a device |
| CRUD | `/api/device-templates[/:id]` | Tenant-level device templates |
| GET | `/api/device-templates/:id/diff` | What was changed in a template: `?against=original` (default), or `parent`, the one it was copied from |
| GET | `/api/device-templates/:id/export` | Download a template as JSON |

### Signed In

| Method | Path | Description |
|---|---|---|
| GET | `/api/signed-in` | Phones and apps signed in now; `live` is false when FreeSWITCH can't be asked |
| POST | `/api/signed-in/sign-out` | End one: `call_id` from the list, `keep_out` to also stop it signing in again (where `can_keep_out`) |

### Client Registrations

| Method | Path | Description |
|---|---|---|
| GET | `/api/registrations` | List client registrations |
| POST | `/api/registrations/provision` | Provision new registration |
| DELETE | `/api/registrations/:id` | Delete registration |
| GET | `/api/registrations/unassigned` | List unassigned registrations |
| POST | `/api/registrations/:id/assign` | Assign registration to extension |
| GET | `/api/registrations/extension/:id` | List registrations for extension |

### Voicemail

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/voicemail/boxes[/:ext]` | Voicemail box management. `email_notify`, `attach_file`, `delete_after_email` and `transcribe_mode` (`automatic`, `on_demand`, `off`) are the box's own; null inherits |
| GET / POST / DELETE | `/api/voicemail/boxes/:ext/greeting` | The box's own greeting: play it, upload one (`file`, up to 10 MB; WAV and MP3 are kept as they are, other sound is converted), have a voice read one (JSON `{text, provider, voice_id, speed}`), or go back to the standard one. `greeting_path` on the box is read-only |
| GET | `/api/voicemail/boxes/:ext/messages` | List messages in box |
| GET | `/api/voicemail/messages/:id` | Get message details |
| DELETE | `/api/voicemail/messages/:id` | Delete message |
| POST | `/api/voicemail/messages/:id/read` | Mark message as read |
| GET | `/api/voicemail/messages/:id/stream` | Stream message audio |
| POST | `/api/voicemail/messages/:id/transcribe`, `/api/voicemail/messages/:id/summarize` | Transcribe or summarize a message now |
| GET | `/api/voicemail/emails` | The last 30 days' voicemail emails, and how sending went |
| POST | `/api/voicemail/emails/:id/retry` | Send one again |
| GET/PUT | `/api/voicemail/boxes/:ext/on-call` | Who is called when the box gets a message |
| GET | `/api/voicemail/on-call/alerts` | The latest alerts |
| POST | `/api/voicemail/on-call/alerts/:id/stop` | Stop one |

### Recordings

| Method | Path | Description |
|---|---|---|
| GET | `/api/recordings` | List recordings |
| GET | `/api/recordings/config` | Get recording configuration |
| GET | `/api/recordings/:id` | Get recording |
| DELETE | `/api/recordings/:id` | Delete recording |
| GET | `/api/recordings/:id/stream` | Stream recording |
| GET | `/api/recordings/:id/download` | Download recording |
| PUT | `/api/recordings/:id/notes` | Update recording notes |
| GET | `/api/recordings/:id/transcription` | Get transcription |
| POST | `/api/recordings/:id/transcribe`, `/api/recordings/:id/summarize` | Transcribe or summarize now |
| POST | `/api/live/recording/start` | Record a call in progress: `uuid`, or `sip_call_id` for your own softphone's call |
| POST | `/api/live/calls/{uuid}/transfer` | Send a person on a call to `to` (extension, queue, number or code). 409 `refused`, or `no_route` / `needs_code`, which `anyway: true` overrides. Here and below, `uuid` is a party's from `/api/operator-panel` |
| POST | `/api/live/calls/{uuid}/park` | Park them in the first free slot; returns `slot` and `pickup_code` |
| POST | `/api/live/calls/{uuid}/listen` | Ring extension `from`, which needs Monitor calls, to `listen`, `whisper` or `barge` (`mode`) on a colleague's call |
| GET | `/api/live/captions?sip_call_id=` | Captions of your own softphone's call: `mode` (`off`, `on_demand`, `automatic`), `state` and `error`. The lines arrive on `/api/ws/notifications` |
| POST | `/api/live/captions/start`, `/api/live/captions/stop` | Start or stop them, with `sip_call_id`, when the mode is `on_demand` |
| GET | `/api/live/listeners` | Extensions that may listen in |
| POST | `/api/live/recording/stop` | Stop a recording started that way or with `*3`; automatic recordings carry on |

### IVR Menus

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/ivr/menus[/:id]` | IVR menu management |
| POST | `/api/ivr/menus/:id/test` | Place a test call to the menu |

### Queues

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/queues[/:id]` | Queue management. `answer_within` is the time to answer in, in seconds. `alert_share` (percent of the day's calls) and `alert_wait` (seconds) turn alerts on, 0 is off; `alert_emails` get them besides the admins. `return_hours` (0 is off, up to 2160) rings the agent an outside caller last dealt with first, for `return_ring_sec` (5 to 60) seconds. `skill_wait` is how many seconds a caller waits for an agent with the skill they need before the others are rung, 0 is for ever. `survey_on`, `survey_questions` (up to 3 of `{name, text, sound}`) and `survey_days` are its survey |
| GET, PUT | `/api/queues/skills` | The tenant's skills: `[{id, name, extension_ids}]`. PUT takes the whole list as `skills`; one sent with its `id` keeps it. 400 when one that is left out is still asked for |
| GET | `/api/queues/:id/agents` | List queue agents |
| POST | `/api/queues/:id/agents` | Add agent to queue |
| DELETE | `/api/queues/:id/agents/:agentId` | Remove agent |
| POST | `/api/queues/:id/agents/:agentId/pause` | Pause agent |
| POST | `/api/queues/:id/agents/:agentId/unpause` | Unpause agent |
| GET | `/api/queues/wallboard` | Admin: each queue's waiting callers and agents' states now, and callbacks. `today` has the `calls` that ended today and those answered `within` the queue's `answer_within` seconds. `live` is false when FreeSWITCH couldn't be read. A waiting caller's `priority` and `skill` are there when they have one |
| POST | `/api/queues/:id/callbacks/:callbackId/cancel` | Admin: cancel a callback that hasn't started (409 once it has) |

### Ring Groups, Speed Dials, Conferences

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/ring-groups[/:id]` | Ring group management |
| CRUD | `/api/speed-dials[/:id]` | Speed dial group management |
| CRUD | `/api/conferences[/:id]` | Conference room management |
| GET | `/api/conferences/:id/stats` | Conference statistics |
| GET | `/api/conferences/:id/sessions` | Session history |
| GET | `/api/conferences/sessions/:sessionId/participants` | Who was in a session |
| Various | `/api/conferences/live/*` | Live conference control (mute, kick, lock, record, etc.) |

### Numbers/DIDs

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/numbers[/:id]` | The tenant's numbers and where they ring. A tenant admin adds and removes those on its own trunks (`own_trunk_id`), and others only with `add_numbers` (below). A GET also says what may be added: `may_add`, `own_trunks`. `return_hours` (0 is off, up to 2160) first rings whoever last called or spoke to the caller within that time, for `return_ring_sec` (5 to 60) seconds, only during `return_time_condition_id` if set. `missed_text_on` texts callers nobody answers: `missed_text_from_id` (one of the texting numbers, null for this one), `missed_text_open` and `missed_text_closed` (up to 320 characters, empty for the wording in `missed_text_defaults`), `missed_text_hours_id` (the time condition that says when it's open) `queue_priority` (`high`, `urgent`, or empty) and `queue_skill_id` say where its callers stand in a queue; each of `caller_rules` can have its own |
| POST | `/api/numbers/:id/location` | Assign number to E911 location |
| DELETE | `/api/numbers/:id/location` | Unassign from location |

### Routing

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/routing/inbound[/:id]` | Stored inbound routes. Calls use only those written as XML, for numbers that aren't in `/api/numbers`; the UI no longer makes them |
| POST | `/api/routing/inbound/reorder` | Reorder inbound routes |
| CRUD | `/api/routing/outbound[/:id]` | Stored outbound routes. Saved in the `default` context, which tenants' calls don't use: use `/api/dial-plans`, or the system's carrier routes |
| POST | `/api/routing/outbound/reorder` | Reorder outbound routes |
| POST | `/api/routing/outbound/defaults` | Create default US/CAN routes |
| CRUD | `/api/routing/blocks[/:id]` | Call block management |
| POST | `/api/routing/blocks/import` | Block a list of numbers; returns the ones it skipped and why |
| CRUD | `/api/number-lists[/:id]` | Lists of numbers that routing rules match (tenant admins). Send `numbers` as text, or `source_url` with `every_minutes`. The provider's are at `/api/system/number-lists` |
| GET | `/api/number-lists/:id/numbers` | The first 100 numbers on a list; with `q`, whether a number is on it and by which line |
| POST | `/api/number-lists/:id/refresh` | Fetch the list now; `accept` takes one that lost more than half its numbers |
| CRUD | `/api/trunks[/:id]` | Trunks a tenant adds itself (tenant admins), once the provider sets `own_trunks` with `PUT /api/system/tenants/:id/routing`. The list has each trunk's state, how many are allowed (`limit`) and the address carriers send calls to (`send_to`). `sip_headers`, a list of `{name, value}`, goes on calls out; a header sent without a value keeps the saved one. Passwords and headers' values are never returned |
| GET | `/api/routing-rules` | The tenant's rules for calls out, in order (tenant admins) |
| POST/PUT/DELETE | `/api/routing-rules[/:id]` | Add, change or delete one |
| PUT | `/api/routing-rules/:id/enabled` | Turn one on or off |
| PUT | `/api/routing-rules/order` | Put them in order: every rule's id, first to last |
| POST | `/api/routing-rules/test` | What would happen to a call to `number` from `extension`. Places no call |
| CRUD | `/api/call-limits[/:id]` | The tenant's call limits: `who` (`extension`, `tenant`), `kind` (empty for every outside call, `international`, `premium`…), `period` (`hour`, `day`), `calls`, `minutes`, `action` (`warn`, `stop`), `enabled`. The list also has the provider's limits (`provider`), what was reached in 30 days (`hits`) and `countries` |
| PUT | `/api/call-limits/countries` | Where abroad the tenant may call (`countries`, such as `["+44", "+1876"]`); empty is everywhere |
| POST | `/api/call-limits/hits/:id/allow` | Start a limit's count over after it was reached; not for the provider's |
| CRUD | `/api/account-codes[/:id]` | The tenant's account codes (tenant admins). Send the digits as `pin`; they are never returned. The list also names the rules that ask for a code (`routes`) and how many codes work for each |
| POST | `/api/account-codes/import` | Add up to 2,000 codes (`codes`); returns the ones it skipped and why |
| PUT | `/api/account-codes/check` | The connector that decides on codes that aren't on the list (`connector_id`, `path`, `enabled`); `connector_id` 0 stops asking |
| POST | `/api/account-codes/check/test` | Ask it about a code now (`pin`, `number`, `tags`), without a call |
| POST | `/api/routing/plan` | The tenant's generated dial plan, step by step; with `number` (and `extension`, or `incoming` and `from`, and `at`), the way a call takes |
| GET | `/api/routing/debug` | The generated dial plan as raw XML |
| GET | `/api/call-map` | The tenant's call routing as a graph (`nodes`, `edges`, `entries`, `unreached`), worked out from its numbers, time conditions, call flows, IVR menus, ring groups, queues and extensions. Drawn by the Call Flows page |
| GET | `/api/destinations` | What a call can be sent to: each type with its items |
| GET | `/api/destinations/usage` | What sends calls to an item: `?type=queue&target=8000` |
| GET | `/api/dial-codes/check` | Whether a number or code is free: `number`, `regex` for a feature code's pattern, `exclude_kind` and `exclude_id` for the item being edited |
| POST | `/api/check-dial-code` | The same question, older form |

### Dial Plans, Feature Codes, Time Conditions, Holidays, Call Flows

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/dial-plans[/:id]` | Dial plan management. Needs `dialplan_name` and `details` that start with a condition (or, from a system admin, `dialplan_xml`); an empty `dialplan_context` is the tenant's own, which its calls use. For tenant admins, `bridge` takes only the tenant's extensions and `transfer` only a number: outside calls go through the outbound routes. `$1` needs a condition that captures digits. They play stock sounds, tones and the tenant's own files, record only to `${recordings_dir}/${domain_name}/`, and use only the tenant's own rooms, parking lots and queues |
| CRUD | `/api/feature-codes[/:id]` | Feature code management |
| GET | `/api/feature-codes/system` | List system feature codes |
| GET | `/api/feature-codes/modules` | List available modules |
| GET | `/api/feature-codes/functions` | What a code can do, and the options of each |
| POST | `/api/feature-codes/provision` | Provision feature code modules |
| DELETE | `/api/feature-codes/deprovision` | Deprovision modules |
| CRUD | `/api/time-conditions[/:id]` | Time condition management |
| CRUD | `/api/holidays[/:id]` | Holiday list management |
| POST | `/api/holidays/:id/sync` | Sync holidays from external source |
| CRUD | `/api/call-flows[/:id]` | Call flow management |
| POST | `/api/call-flows/:id/toggle` | Toggle call flow state |

### Audio: recordings, music on hold, system prompts

A tenant's own. The same paths under `/api/system` (system admin) are for what every tenant shares. Uploads are multipart with `file`, in any common audio format up to 25 MB, and are converted.

| Method | Path | Description |
|---|---|---|
| GET/POST/PUT/DELETE | `/api/audio-library[/:id]` | Recordings. The list includes shared ones (`shared: true`), which a tenant can't change. One that is played somewhere can't be deleted (409 says where) |
| POST | `/api/audio-library/speak` | A recording a voice reads from `text`. Ready when `status` is empty; `PUT /:id` with other text makes it again in the same place |
| PUT | `/api/audio-library/:id/file` | Other audio in the same recording |
| GET | `/api/audio-library/:id/stream` | Play it |
| GET | `/api/audio-library/voices` | Voices for `speak` and for menus; `default` is the tenant's voice for spoken text |
| GET | `/api/greetings/voices` | The same list |
| POST | `/api/audio-library/voices/listen` | WAV of `{voice, text, speed}` as callers will hear it. Saving the same text, voice and speed afterwards isn't counted again. `voice` is `flite\|slt` or `profile:3\|alloy`; without it the tenant's, and without `text` a sample |
| GET/POST/PUT/DELETE | `/api/audio-library/phrases[/:id]` | Phrases: `{name, description, pieces}`. A piece is `{type: "sound", sound}`, `{type: "text", text, voice}`, `{type: "value", value, format}` (`digits`, `number`, `spelled`, `currency`, `date`, `time`, `datetime`) or `{type: "pause", ms}`. Played as `phrase:<id>` where a menu, queue (`join_sound`), broadcast or reminder call takes a sound. One that is played somewhere can't be deleted (409) |
| POST | `/api/audio-library/phrases/listen` | WAV of `{pieces}`, with samples for what a call fills in |
| GET/POST | `/api/media/playlists` | Hold music playlists with their tracks, and what callers hear by default |
| PUT | `/api/media/playlists/default` | What callers on hold hear: `{"value": "local_stream://…"}`, or null for what's above |
| PUT/DELETE | `/api/media/playlists/:key` | Rename or delete a playlist |
| POST/DELETE | `/api/media/playlists/:key/tracks` | Add a track, or delete one (`?name=`) |
| GET | `/api/media/playlists/:key/tracks/stream` | Play a track (`?name=`, and `shared=1` for a shared playlist) |
| GET/POST/DELETE | `/api/media/prompts` | Built-in prompts of a voice (`pack`), replace one (`path`, `file`), restore the original (`?path=`) |
| GET | `/api/media/prompts/stream` | Play a prompt (`?pack=&path=`) |
| GET | `/api/media/sounds`, `/api/media/music/streams` | What sound and music pickers offer (tenant only) |
| DELETE | `/api/media/sounds` | Delete a tenant's sound from outside the Audio page |

### CDR, Audit, Reports

| Method | Path | Description |
|---|---|---|
| GET | `/api/cdr` | List call detail records. Filters: `number` (one of the tenant's numbers, called or calling), `extension`, `direction`, `status`, `result`, `search` (notes too), `start_date`, `end_date`; `sort` and `order`; `page` and `limit`. `total` and `statuses` count every match |
| GET | `/api/cdr/:id` | Get CDR detail |
| PUT | `/api/cdr/:id/note` | Write a call's `note` (up to 2000 characters) and `result` (a name on the list, or empty). `version` is the one you read, 0 for a call without a note; 409 with what's there now when someone changed it since |
| GET, PUT | `/api/cdr/results` | The results to pick from. PUT takes the whole list, `results: [{id, name}]`, in order; one sent with its `id` is renamed, on past calls too |
| GET | `/api/cdr/:id/journey` | The call's steps: where it went and what happened there |
| GET | `/api/cdr/export` | Export CDR as file, with the list's filters |
| GET | `/api/audit-logs` | List audit logs. Filters: `q` (every word, in the user, action, resource or address), `category` (`security`, `user`, `telephony`, `configuration`), `severity`, `since` (RFC 3339), `action`, `user_id`; `page` and `limit`. `total` counts every match, and each entry says its `category` |
| GET | `/api/audit-logs/export` | The same entries as a CSV file, with the list's filters |
| GET | `/api/reports/call-volume` | Calls by `interval` (`hour`, `day`, `week`). `period` is on the tenant's clock: `2026-12-30`, or `2026-12-30T14:00` by the hour. Reports take `start` and `end` (`YYYY-MM-DD`, days in the tenant's time zone, `end` included) or `last` (days up to today); without them, the last 30 days |
| GET | `/api/reports/agent-performance` | Agent performance report |
| GET | `/api/reports/queues` | What became of queue callers: `start`, `end`, `by` (`queue`, `day`, `hour`), `queue` (an id), `within` (seconds). Also as CSV: `/api/reports/export?type=queues`, where `by` can be `agent`. `surveys` has how many callers were asked and answered, and the average of each question |
| GET | `/api/reports/extension-usage` | Each extension: `made_outside`, `made_inside`, `answered`, `missed`, `talk_sec` |
| GET | `/api/reports/kpi` | Totals: calls, answered, missed, answer rate, average length |
| GET | `/api/reports/number-usage` | Calls in to each number: `calls`, `answered` (menus and voicemail too), `spoke` (put through to someone), `talk_sec`, `last_call`; `own` is false for a number the tenant no longer has |
| GET | `/api/reports/call-results` | Calls and `talk_sec` by `result`; an empty one is the calls without |
| GET | `/api/reports/call-quality` | Call quality: totals, groups and the worst calls |
| GET | `/api/reports/export` | CSV: `type` is `call-volume`, `extensions`, `numbers`, `queues`, `call-quality` or `call-results` |

### Messaging, Chat, Contacts, Fax

| Method | Path | Description |
|---|---|---|
| GET | `/api/messaging/conversations[/:id]` | Texting threads the viewer may see (shared and personal numbers, one per outside person), with the caller's own `unread` and who has each (`assigned_name`). Filters: `status`, `assigned=me\|none\|<ext id>`, `number`. `/:id` gives `{thread, messages}` with each message's `direction` and `sender_name`, and marks it read for the caller |
| POST | `/api/messaging/send` | Send a text: `{thread_id, body}` to reply, or `{from, to, body}` to start or continue that person's thread. As `multipart/form-data`, add up to 10 `media` files (pictures are resized for carriers; needs `PUBLIC_URL`) |
| GET | `/api/messaging/attachments/:id` | A text's attachment, for those who may see its thread |
| GET | `/api/messaging/messages/:id/events` | A text's history: queued, each try, delivery reports |
| PUT | `/api/messaging/conversations/:id/assign` | `{extension_id}` (null: nobody). Members claim or let go; admins assign to a member of the number |
| PUT | `/api/messaging/conversations/:id/status` | `{status: open\|resolved}` |
| POST | `/api/messaging/conversations/:id/unread` | `{message_id}`: unread again from that message, for the caller only |
| GET | `/api/messaging/my-numbers` | `{data, extension_id, admin}`: the texting numbers the caller may send from, default first, and who they are to the inbox. The inbox endpoints are open to phone portal users, for their own numbers |
| GET | `/api/messaging/replies` | The tenant's ready-made replies, in order: `{data: [{id, title, body}], name}`. `{name}` in a body stands for the organization (`name`), `{person}` for the person's first name. Open to phone portal users |
| PUT | `/api/messaging/replies` | `{replies: [{title, body}]}` replaces the list. Up to 100, titles up to 60 characters and bodies up to 1,000 |
| GET | `/api/media/m/:token` | Public: an attachment for the carrier sending it, by a signed link valid for an hour |
| GET/PUT/POST/DELETE | `/api/messaging/numbers/*` | SMS number management. `/numbers/:id/assignments` lists a number's members: any number for a shared inbox, one owner for a personal number (a second gets 409). Members see only their numbers' threads; admins see all. |
| GET/PUT | `/api/messaging/settings` | The tenant's texting settings |
| GET/DELETE | `/api/messaging/opt-outs[/:id]` | People who asked not to be texted |
| GET/POST | `/api/chat/threads` | Chat threads |
| GET | `/api/chat/threads/:id` | One thread |
| POST | `/api/chat/threads/:id/messages` | Send chat message |
| GET/POST | `/api/chat/rooms` | Chat rooms |
| POST | `/api/chat/rooms/:id/join` | Join one |
| GET/POST | `/api/chat/queues` | Chat queues |
| CRUD | `/api/contacts[/:id]` | Shared contacts. The list takes `search`, `page` and `limit`, and gives `total` |
| GET | `/api/contacts/export` | The contacts as a CSV file the import reads. Takes `search` |
| POST | `/api/contacts/import/check` | What importing a CSV file would do, line by line, without saving: `secret_text` is the file |
| POST | `/api/contacts/import` | Add and update contacts from a CSV file (`secret_text`, up to 5,000 lines). Lines that can't be used are left out. 409 if the file as a whole can't be read |
| POST | `/api/contacts/delete` | Delete every contact a `search` finds (empty: all). `count` is how many you expect; 409 if it's another number |
| GET/PUT | `/api/contacts/phonebook` | Whether desk phones get the contacts: `on_phones` |
| GET | `/api/contacts/lookup` | Lookup contact by phone |
| POST | `/api/contacts/:id/sync` | Send the contact to the tenant's webhook |
| Various | `/api/fax/*` | Fax boxes, jobs, endpoints, send/receive |

### Paging, Broadcast, Provisioning, Live Ops

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/bridges[/:id]` | Extension numbers that ring an outside SIP address (changes need a system admin) |
| CRUD | `/api/page-groups[/:id]` | Paging groups |
| CRUD | `/api/broadcast[/:id]` | Call broadcasts; saving calls nobody. A running or finished one can't be changed |
| POST | `/api/broadcast/:id/start` | Start or resume; `{"at": "2026-05-31T09:00"}` (tenant's time, or with a zone) schedules it |
| POST | `/api/broadcast/:id/stop` | Pause, or take off the schedule; calls under way finish |
| GET | `/api/broadcast/:id/recipients` | How each call went; `status`, `limit`, `offset` |
| GET/POST/DELETE | `/api/broadcast/opt-outs[/:id]` | Numbers broadcasts never call (`{"numbers": [...]}` to add) |
| CRUD | `/api/wakeup-calls[/:id]` | Wake-up calls (`extension`, `time` HH:MM, optional `date`, `recurrence` once/daily/weekdays, `status`); `?status=pending,active` filters |
| POST | `/api/wakeup-calls/:id/cancel` | Cancel a wake-up call |
| CRUD | `/api/provisioning-templates[/:id]` | Provisioning templates |
| GET | `/api/live/calls`, `/api/live/queue-stats`, `/api/live/registrations` | Calls in progress, queues and signed-in phones now |
| POST | `/api/live/calls/:uuid/hangup` | End a call |
| POST/DELETE | `/api/live/calls/:uuid/transcription` | Start or stop live transcription; `GET /api/live/transcriptions` lists them |
| POST | `/api/live/originate` | Place a call |
| GET | `/api/dashboard` | A tenant's dashboard figures: active calls, extensions online, failed calls in the last hour |
| GET | `/api/bell` | The alerts of the last 7 days: emergency calls, voicemails nobody on call took, faxes that weren't sent and call limits reached; and what is wrong now with queues, the tenant's trunks or sign-ins (`queue`, `trunk`, `attack`). An admin of only some areas gets those of theirs. Each has `kind`, `title`, `message`, `at`, `link` and `new` |
| PUT | `/api/bell/seen` | Marks those up to `at` as seen by the caller |
| GET | `/api/operator-panel` | Operator panel data |

### Admin Users and Permission Groups

| Method | Path | Description |
|---|---|---|
| GET/POST/PUT/DELETE | `/api/users[/:id]` | Sign-in accounts. `permission_group_id` limits a `tenant_admin` to a group; `0` is full access. Nobody can change their own |
| POST | `/api/users/:id/sessions/end` | Sign a user out everywhere |
| POST | `/api/users/:id/mfa/reset` | Remove their two-step sign-in, for a lost phone, and sign them out |
| GET | `/api/permission-groups` | The tenant's groups, with `users` and `providers` counts, and `areas`: every area a group can open |
| POST/PUT | `/api/permission-groups[/:id]` | `{name, description, areas}`, where `areas` is `{"hours": "manage", "live": "view"}`. An area left out is closed |
| DELETE | `/api/permission-groups/:id` | 409 while a user or a sign-in provider has it |

These need full access. A limited admin's request outside their group is answered 403 with `code: "no_access"` and the `area` it needs. `GET /api/auth/me` has their own `access`: `{full, group, areas}`. Which route is in which area is in `api/router/admin_areas.go`: a new tenant route has to be added there (a test checks), and is refused to limited admins until it is.

### Tenant Settings

| Method | Path | Description |
|---|---|---|
| GET/PUT | `/api/tenant/settings` | General tenant settings |
| GET | `/api/tenant/settings/values` | Settings that have defaults, with what applies and where it comes from (tenant, plan or system) |
| PUT | `/api/tenant/settings/values/:module/:key` | Set one, or go back to the default. 403 `setting_locked` if the plan or system locked it |
| GET | `/api/tenant/settings/extension` | The same for one extension (`?extension=`) |
| GET | `/api/tenant/modules` | Which modules are on |
| PUT | `/api/tenant/modules/:key` | Turn one on or off for the tenant |
| GET | `/api/tenant/setup-checklist` | What is left to set up |
| GET | `/api/usage` | What the tenant uses of each limit of its plan; `limit` -1 is unlimited |
| GET | `/api/locale` | The tenant's country and time zone, for forms to start with |
| POST | `/api/tenant/provisioning-secret` | A new provisioning secret. Phones with the old address stop getting settings |
| GET/PUT | `/api/tenant/branding` | Tenant branding |
| GET/PUT | `/api/tenant/smtp` | SMTP configuration |
| POST | `/api/tenant/smtp/test` | Send yourself a test with the saved settings |
| GET | `/api/tenant/email-templates` | The wording of emails |
| PUT/DELETE | `/api/tenant/email-templates/:kind` | Change it, or go back to the standard wording |
| POST | `/api/tenant/email-templates/:kind/test` | Send yourself a test |
| GET/PUT | `/api/tenant/sign-in-policy` | Whether admins may sign in with a password, or only with single sign-on |
| GET/POST/PUT/DELETE | `/api/tenant/sso-providers[/:id]` | Single sign-on providers |
| GET/POST/PUT/DELETE | `/api/tenant/api-keys[/:id]` | Keys for [`/api/v1`](#public-api). The key itself is only in the answer that creates it |
| GET/POST/PUT/DELETE | `/api/tenant/integrations/connectors[/:id]` | Other systems CallSign talks to; see [INTEGRATIONS_DESIGN.md](INTEGRATIONS_DESIGN.md) |
| POST | `/api/tenant/integrations/connectors/:id/test` | Send one a test |
| POST | `/api/tenant/integrations/connectors/:id/rotate-secret` | A new signing secret; the old one works for 24 hours more |
| GET/POST/PUT/DELETE | `/api/tenant/integrations/subscriptions[/:id]` | Which events go to a connector |
| POST | `/api/tenant/integrations/subscriptions/:id/redeliver-dead` | Send its failed events again |
| GET | `/api/tenant/integrations/deliveries[/:id]` | Events sent, and the answers |
| POST | `/api/tenant/integrations/deliveries/:id/redeliver` | Send one again |
| GET | `/api/tenant/ai-usage` | The last 12 months it used something in: characters spoken, minutes transcribed, summaries, and what its own providers did |
| GET/POST/PUT/DELETE | `/api/tenant/speech-profiles[/:id]` | The tenant's own speech providers: `transcribes`, `speaks` or both. `transcribes` needs the transcription module. The list's `spoken_voice` is the voice in use |
| GET | `/api/tenant/speech-profiles/:id/voices` | A provider's voices |
| POST | `/api/tenant/speech-profiles/:id/test`, `/api/tenant/speech-profiles/:id/speak` | Test a provider, or hear it |
| GET/POST/PUT/DELETE | `/api/tenant/llm-profiles[/:id]` | The tenant's own language models, for summaries (needs the transcription module, as do the templates); `POST /:id/test` tests one |
| GET/PUT/DELETE | `/api/tenant/summary-templates[/:kind]` | What summaries are asked for; `POST /:kind/preview` tries it |
| POST | `/api/tenant/speech-profiles/:id/default`, `/api/tenant/llm-profiles/:id/default` | Transcribe or summarize with this one. The voice is the `call_handling/spoken_voice` setting: `profile:<id>\|` is a provider's usual voice |
| DELETE | `/api/tenant/speech-profiles/default`, `/api/tenant/llm-profiles/default` | Use the system's again |
| GET/PUT | `/api/tenant/messaging` | Messaging settings |
| GET | `/api/classes-of-service` | Classes of service, with how many extensions and profiles use each |
| POST/PUT/DELETE | `/api/classes-of-service[/:id]` | Create, change, delete (409 while in use); tenant admins. A new class must send `toll_allow`: `none`, a list such as `local,domestic`, or an empty string for every call |
| CRUD | `/api/tenant/locations[/:id]` | E911 locations |
| CRUD | `/api/tenant/sites[/:id]` | Sites (offices). `extension_ids` are all the people at one; fields left out keep their value |
| GET/PUT | `/api/tenant/emergency-alerts` | Who is told when someone dials an emergency number |
| POST | `/api/tenant/emergency-alerts/test` | Send them a test |
| GET | `/api/tenant/emergency-calls` | Emergency calls made, with who was told |
| GET | `/api/tenant/emergency-routing` | Whether emergency numbers can be called from each location |
| CRUD | `/api/system/call-limits[/:id]` | Limits on tenants' outside calls (system admins), as `/api/call-limits` with `only_tenant` or `only_plan`; neither is for all |
| POST | `/api/system/call-limits/hits/:id/allow` | Start any tenant's count over |
| GET/POST/PUT/DELETE | `/api/system/call-blocks[/:id]` | Numbers blocked for every tenant (system admins) |
| POST | `/api/system/call-blocks/import` | Block a list of numbers for every tenant; returns the ones it skipped and why |
| GET/POST/PUT/DELETE | `/api/system/countries[/:code]` | Countries tenants can be in. Built-in ones take only `emergency_numbers`, added to their own; an added one can't be deleted while in use (system admins) |
| GET/POST/PUT/DELETE | `/api/system/emergency-routes[/:id]` | Trunks for emergency calls: everyone, a country, a tenant or a location (system admins) |
| GET | `/api/system/emergency-routes/check` | Where each tenant's emergency calls would go (system admins) |

---

## System Admin Endpoints

All system endpoints require `system_admin` role. Prefix: `/api/system`.

### Tenants & Profiles

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/system/tenants[/:id]` | Tenant management |
| POST | `/api/system/tenants/setup` | Create a tenant with its extensions and the rest from one request; `?dry_run=true` only checks it. 422 has an error for each field |
| GET | `/api/system/tenants/:id/deletion-preview` | What deleting it would erase |
| GET | `/api/system/tenants/:id/modules` | A tenant's modules |
| PUT | `/api/system/tenants/:id/modules/:key` | Turn one on or off |
| GET/POST | `/api/system/tenants/:id/exports` | Exports of a tenant; start one with a `passphrase` |
| POST | `/api/system/tenant-exports/:id/link` | A download link for a few minutes |
| DELETE | `/api/system/tenant-exports/:id` | Delete an export |
| POST | `/api/system/tenant-imports` | Start uploading an export file: `size` |
| PUT | `/api/system/tenant-imports/:id/upload` | One piece of the file |
| POST | `/api/system/tenant-imports/:id/preview` | What it would create, or why it can't: `passphrase` |
| POST | `/api/system/tenant-imports/:id/import` | Create the tenant |
| GET/DELETE | `/api/system/tenant-imports/:id` | How it is going, or drop it |
| CRUD | `/api/system/tenant-profiles[/:id]` | Tenant profiles (limits, features) |
| GET | `/api/system/tenant-profiles/:id/modules`, `/api/system/tenant-profiles/:id/settings` | A plan's modules and settings |
| PUT | `/api/system/tenant-profiles/:id/modules/:key`, `/api/system/tenant-profiles/:id/settings/:module/:key` | Set one for every tenant on the plan |

### System Numbers & Number Groups

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/system/numbers[/:id]` | Every number on the server, the tenants' and the spare ones, each with its `trunk` and its `destination`. Filters: `tenant_id`, `status`. A `tenant_id` in POST or PUT gives the number to that tenant, and `null` takes it back; the number itself can't be changed. An `own_trunk_id` puts it on that trunk of the tenant's own, and `null` brings it back to yours; where it rings stays. Moved to another tenant without one, it's on your trunks. `by_tenant` marks a number on the tenant's own trunk; `also` names other tenants with an entry for the number, which get no calls to it |
| POST | `/api/system/numbers/:id/assign` | Give the number to a tenant (`tenant_id`). One that had it loses it, with where it rang |
| POST | `/api/system/numbers/:id/unassign` | Take the number back from its tenant |
| GET/PUT | `/api/system/tenants/:id/routing` | The trunks and system rules a tenant's own rules may use, and `own_trunks`. Among what a tenant may use: `add_numbers` lets its admins add and remove numbers on your trunks |
| CRUD | `/api/system/number-groups[/:id]` | Number groups. Neither calls nor texts use them, and the UI no longer shows them |
| POST | `/api/system/number-groups/:id/reorder-gateways` | Reorder gateway priority |
| GET/POST/PUT/DELETE | `/api/system/number-groups/:id/routing-rules[/:ruleId]` | Rules of a group, and `POST …/reorder` |

### SIP Infrastructure

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/system/gateways[/:id]` | SIP trunk/gateway management. `ping` is the seconds between checks that the carrier answers, 5 to 3600, empty for none. `sip_headers` works as on `/api/trunks` |
| GET | `/api/system/gateways/status` | Live gateway status. With several servers, `server` is the one a trunk is on, when it is on just one |
| POST | `/api/system/gateways/:id/restart` | Take a trunk down and load it again from its settings |
| GET/POST/PUT/DELETE | `/api/system/outbound-routes[/:id]` | The system's routes for outside calls |
| POST | `/api/system/outbound-routes/usual` | Add the usual routes for a `country` on one trunk (`gateway_id`) |
| CRUD | `/api/system/number-lists[/:id]` | The provider's number lists, with `/:id/numbers` and `/:id/refresh` as for a tenant |
| CRUD | `/api/system/sip-profiles[/:id]` | SIP profile management |
| POST | `/api/system/sip-profiles/sync` | Create `internal` and `external` if they're missing, and write every profile's file again |

### Sofia Control (Live FreeSWITCH)

| Method | Path | Description |
|---|---|---|
| GET | `/api/system/sofia/status` | `data` is what FreeSWITCH says; `profiles` has for each running profile its `registrations`, `trunks` and `calls`. A number that can't be read is left out |
| GET | `/api/system/sofia/profiles/:name/status` | Profile status |
| GET | `/api/system/sofia/profiles/:name/registrations` | Profile registrations |
| GET | `/api/system/sofia/profiles/:name/gateways` | Profile gateways |
| POST | `/api/system/sofia/profiles/:name/restart` | Restart profile |
| POST | `/api/system/sofia/profiles/:name/start` | Start profile |
| POST | `/api/system/sofia/profiles/:name/stop` | Stop profile |
| POST | `/api/system/sofia/reload-xml` | Reload XML configuration |

### Messaging, Dialplans, ACLs, Media, Security, Settings

| Method | Path | Description |
|---|---|---|
| CRUD | `/api/system/messaging-providers[/:id]` | Messaging provider management |
| POST | `/api/system/messaging-providers/:id/default` | Make it the default |
| GET | `/api/system/messaging-providers/:id/requests` | Its last 100 requests: sends, and what the provider sent |
| CRUD | `/api/system/messaging-numbers[/:id]` | Messaging number management |
| CRUD | `/api/system/dialplans[/:id]` | Global dial plans |
| PUT | `/api/system/dialplans/order` | Put them in order: `{"ids":[3,1,2]}`, all of them |
| CRUD | `/api/system/acls[/:id]` | Access control lists |
| POST/PUT/DELETE | `/api/system/acls/:id/nodes[/:nodeId]` | ACL nodes/entries |
| | `/api/system/audio-library`, `/api/system/media/…` | Shared recordings, hold music and prompts: see Audio above |
| CRUD | `/api/system/device-templates[/:id]` | System device templates |
| GET | `/api/system/device-templates/:id/diff` | The same for a system template |
| CRUD | `/api/system/device-manufacturers[/:id]` | Device manufacturers |
| CRUD | `/api/system/firmware[/:id]` | Phone firmware versions; `GET /:id` also lists the phones each is for |
| PUT | `/api/system/firmware/:id/upload?offset=n` | One piece of the file, as the body; the last makes it ready |
| POST | `/api/system/firmware/:id/set-default` | `{in_use}`: send the version to every phone of its models, or stop |
| POST/DELETE | `/api/system/firmware/:id/phones/:device` | Try the version on one phone, or end the trial |
| POST | `/api/system/firmware/:id/tell` | Ask the waiting phones that are signed in to update now, 3 seconds apart |
| GET | `/api/firmware/:uuid/*` | The file, for phones (no sign-in; the UUID is random) |
| GET/POST | `/api/system/security/banned-ips` | Blocked addresses; POST blocks one |
| DELETE | `/api/system/security/banned-ips/:ip` | Lift a block |
| GET | `/api/system/security/status` | The blocker's settings and counters |
| GET | `/api/system/settings/values` | Defaults for every tenant |
| PUT | `/api/system/settings/values/:module/:key` | Set one |
| GET/POST/PUT/DELETE | `/api/system/sso-providers[/:id]` | Single sign-on providers for system admins |
| GET/PUT/DELETE | `/api/system/email-templates[/:kind]` | The wording of emails for every tenant; `POST /:kind/test` sends yourself one |
| GET | `/api/system/ai-usage?month=2026-12` | Each tenant's use in a month, and characters by voice provider |
| GET/POST/PUT/DELETE | `/api/system/speech-profiles[/:id]`, `/api/system/llm-profiles[/:id]` | Speech providers and language models for every tenant, with `/default`, `/test` (and `/voices`, `/speak` for speech) as for a tenant |
| GET/PUT/DELETE | `/api/system/summary-templates[/:kind]` | What summaries are asked for; `POST /:kind/preview` tries it |
| GET/POST | `/api/system/backups` | Backups, and start one now |
| PUT | `/api/system/backups/settings` | What they hold, how many are kept, and off-site copies |
| POST | `/api/system/backups/offsite/test` | Try off-site settings without saving them |
| POST | `/api/system/backups/:id/upload` | Send a backup's off-site copy again |
| POST | `/api/system/backups/:id/link` | A download link for a few minutes |
| DELETE | `/api/system/backups/:id` | Delete a backup |
| GET | `/api/system/bell` | The alerts for system admins: trouble with the servers, and backups that failed in the last 7 days. Each has `kind`, `title`, `message`, `at`, `link` and `new` |
| PUT | `/api/system/bell/seen` | Marks those up to `at` as seen by the caller |
| GET/PUT | `/api/system/email` | The email server for the whole system. The password is never returned; `using` says which server is in use |
| POST | `/api/system/email/test` | Send yourself a test through it |
| GET | `/api/system/status` | System status |
| GET | `/api/system/stats` | System statistics |
| GET | `/api/system/servers` | The servers that use this database: `state` is `working`, `waiting`, `stopped` or `lost`. With several that [share the load](guides/SHARED_LOAD.md): `address`, `tenants` on it, whether it `leads`, and `files_copied`: how the copies of its tenants' files are, and `on` which server; `sip`, where the others send it calls, and `no_calls_to`, the servers it can't send any. Any `/api/system` request takes `?server=NAME` to ask that server, and `POST /api/system/tenants` and `/setup` to create the tenant there. A tenant's requests go to its server by themselves, or answer 503 while it isn't running. The WebSocket `/api/ws/notifications` takes `?tenant=ID` for that. Beside `data`, `database` has the `hosts` of the shared database (`state` is `main`, `copy`, `outdated`, `other` or `lost`) and how its `copy` is, null without one. `here` is the server that answered, and `alerts` says to how many system admins (`to`) emails about trouble go, and whether an `email` server is set up |
| DELETE | `/api/system/servers/:name` | Take a server that no longer runs off the list |
| POST | `/api/system/servers/:name/move-tenants?server=NAME` | Move all of a server's tenants to another one. Body as for one tenant. Answers how many moves `started`, and `problems` |
| POST | `/api/system/tenants/:id/move?server=NAME` | Move a tenant to that server. `when_idle` waits until nobody is on a call; without it calls are cut off. `even_lost` moves one whose server isn't running: its files follow when that is back |
| GET | `/api/system/tenants/:id/move` | `data` is its last move, or null, and `copies` those of its files on other servers. `status` is `copying`, `waiting`, `finishing` (it works on the new server, files still follow), `done`, `failed` or `cancelled`. `/move/preview` counts its calls and files and names the trunks that only its server can use |
| DELETE | `/api/system/tenants/:id/move` | Cancel a move that is `copying` or `waiting` |
| GET | `/api/system/logs` | The latest log lines, oldest first: `?source=freeswitch\|api`, `?level=` (that level and worse), `?search=`, `?limit=` (500, at most 5000) |
| GET | `/api/system/xml/debug` | XML debug output |
| GET | `/api/system/config/files` | Config file browser |
| GET | `/api/system/config/file` | Read config file |

---

## User & Extension Portal Endpoints

### User Portal (User-scoped)

| Method | Path | Description |
|---|---|---|
| GET | `/api/user/devices` | User's devices |
| GET | `/api/user/call-history` | Call history |
| GET | `/api/user/voicemail` | Voicemail messages |
| GET/PUT | `/api/user/settings` | User settings |
| GET/POST/PUT/DELETE | `/api/user/greetings[/:id]` | Greetings the user made; `GET /:id/stream` plays one. `use: true` on a new one puts it to use |
| POST | `/api/user/greetings/listen` | WAV of `{voice, text, speed}`, before it's made |
| POST | `/api/user/greetings/:id/activate` | Use it for voicemail |

### Extension Portal (Extension-scoped)

| Method | Path | Description |
|---|---|---|
| GET | `/api/extension/portal/devices` | Extension's devices |
| GET | `/api/extension/portal/call-history` | Calls the extension made, answered or missed, latest first (`limit`, 100 by default, up to 500). `answered_by` is the extension that picked up, `note` what was written about it |
| GET | `/api/extension/portal/call-results` | The results to pick from |
| GET | `/api/extension/portal/call-note` | The note of the softphone's own call (`sip_call_id`), with its `call_id` and a `pass` to write it after leaving the call |
| PUT | `/api/extension/portal/call-note/:uuid` | Write the note of one of your calls, as `/api/cdr/:id/note`. Needs the `pass` until the call has a record |
| GET | `/api/extension/portal/voicemail` | Voicemail |
| GET | `/api/extension/portal/unread` | How many texts and voice messages are unread |
| GET | `/api/extension/portal/webrtc-config` | What the browser phone needs to connect: address, domain, STUN and TURN servers |
| GET | `/api/extension/portal/directory` | The company directory: extensions, queues and ring groups |
| GET/PUT | `/api/extension/portal/settings` | Extension settings. `voicemail_pin` sets a new PIN; empty or missing keeps it, and it is never returned |
| GET/PUT | `/api/extension/portal/call-handling` | The user's own call handling, as `/api/extensions/:ext/call-handling`. PUT saves only do not disturb, ring time, forwarding, the no-answer action and follow me |
| POST | `/api/extension/portal/call-handling/try` | Try a call on it |
| GET | `/api/extension/portal/call-handling/choices` | What a rule can name, the user's own greetings included |
| GET | `/api/extension/portal/destinations` | Where a rule can send a call |
| POST/PUT/DELETE | `/api/extension/portal/call-rules[/:ruleId]` | The user's own rules, and `/reorder` |
| GET/PUT | `/api/extension/portal/status` | The user's own status: `state` (`available`, `busy`, `away` or `dnd`, which is do not disturb itself) and `note` (up to 60 characters). PUT also takes `after`, when it ends: `30m`, `4h`, `today`, empty (until changed) or `keep` |
| PUT | `/api/extension/portal/status/saved` | The statuses they keep to pick again: `{"saved": [{"state", "note"}]}`, up to 12 |
| GET | `/api/extension/portal/directory/status` | How the people in the company directory are now, by extension number: `presence` and `note`. Someone with neither is left out |
| GET | `/api/extension/portal/push` | The server's public key (VAPID), for a browser's push subscription |
| PUT/DELETE | `/api/extension/portal/push/:user` | Ring this browser while the app is closed, or stop. `:user` is its own softphone sign-in; the body is the browser's `PushSubscription` (`endpoint`, `keys`). The endpoint has to be a public https address |
| POST | `/api/push/decline/:id` | Declines a call from its notification. No sign-in: `id` is random, sent only to that device, and works while it rings |
| PUT | `/api/extension/portal/password` | Change extension password |
| GET/POST/PUT/DELETE | `/api/extension/portal/contacts[/:id]` | The extension's own contacts, and the shared ones to read. The list takes `search` and has up to 200 shared ones; `more` is how many it left out |
| GET | `/api/extension/portal/contacts/lookup` | The `name` of a `phone` number's contact, the extension's own first |

---

## Public API

`/api/v1` is for other systems. A request needs an API key (`Authorization: Bearer …`), which a tenant admin makes under **Tenant Settings → API keys** and limits to some scopes. Keys are limited in how often they may ask, and a request can be repeated safely with an `Idempotency-Key`.

It covers faxes, voicemail, recordings, extensions, calls, scheduled calls, texts and events. The OpenAPI document at `GET /api/v1/openapi.json` describes every endpoint and needs no key. [INTEGRATIONS_DESIGN.md](INTEGRATIONS_DESIGN.md) has the background.

---

## FreeSWITCH Internal Endpoints

Authentication is HTTP Basic, with `FREESWITCH_API_KEY` as the password. See [FREESWITCH_INTEGRATION.md](FREESWITCH_INTEGRATION.md).

| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/api/freeswitch/directory` | API key | SIP user directory |
| POST | `/api/freeswitch/dialplan` | API key | Dialplan generation |
| POST | `/api/freeswitch/configuration` | API key | Module configuration |
| POST | `/api/freeswitch/xmlapi` | API key | Combined handler (legacy) |
| POST | `/api/freeswitch/cdr` | API key | CDR ingestion |
| GET | `/api/freeswitch/cache/flush` | API key | Flush XML cache |
| GET | `/api/freeswitch/cache/stats` | API key | Cache statistics |

---

## WebSocket & Webhook Endpoints

| Method | Path | Auth | Description |
|---|---|---|---|
| GET | `/api/system/console` | JWT (via first message) | System Logs WebSocket: live log lines and FreeSWITCH commands, system admins only. `?server=NAME` for another server's |
| GET | `/api/ws/notifications` | JWT (via first message) | Real-time notification WebSocket |
| GET | `/api/ws` | JWT | Live events of the tenant: calls, presence, queues, conferences |
| POST | `/api/webhooks/telnyx/inbound` | Webhook signature | Inbound SMS/MMS webhook |
| POST | `/api/webhooks/telnyx/status` | Webhook signature | SMS delivery status webhook |
| POST | `/api/webhooks/messaging/:uuid/inbound`, `/api/webhooks/messaging/:uuid/status` | Webhook signature | The same for one messaging connector |

---

## Provisioning Endpoints

| Method | Path | Auth | Description |
|---|---|---|---|
| GET | `/api/provision/:tenant/:secret/:mac` | Tenant secret in URL | Device config (secure) |

---

## Internal Service Endpoints

| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/api/internal/fail2ban/report` | `X-Internal-Key` | Report banned IP from fail2ban |
