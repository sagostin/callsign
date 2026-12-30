# Guide: using CallSign for a hotel or other lodging

CallSign has no hotel mode. A hotel turns on the general features it needs, and this guide shows **one way** to set them up. Each section stands on its own, so skip any you don't need. None depends on another unless it says so.

Words like "room" and "guest" below are only labels you choose. CallSign gives them no meaning.

## Room phones

- **Extensions:** one per room. On each extension page, under *Calling out*, add a tag such as `room`. The tag lets you filter the extension list and limit an API key to those phones. [Routing rules](../ROUTING_RULES_DESIGN.md) can go by it too.
- **Display name:** for example "Room 2104". Your property management system (PMS) can rename the phone to the guest at check-in (see *PMS integration*).
- **Outbound calling:** *Classes of Service* holds the sets of calls you allow. A tenant starts with these, and you can add your own:
  - `internal_only` (internal and emergency calls only)
  - `national` (national calls)
  - `every_call` (every call)

  Then give each room phone one of them. The phone's class decides what it may dial, over its profile's, so check-in can open it up and check-out can close it again. A class can't be deleted while phones use it.

## Voicemail without a PIN on the room phone (optional)

Two settings work together:

1. **The feature code:** on the voicemail code (`*97` by default), set *Ask for the PIN* to *Not from the mailbox's own phone, if the mailbox allows it*.
2. **The mailboxes:** set *PIN from the mailbox's own phone* to *Skip*.
   - Set it in Tenant Settings to cover every mailbox.
   - Or set it on each room's extension page, under its voicemail settings.
   - Leave it at *Always ask* for staff mailboxes.

The room's own phone then reaches its messages without a PIN, and any other phone still needs it. "Own phone" comes from how the phone signed in, not from its caller ID.

## PMS integration (optional)

1. **API key:** create one in Tenant Settings → API keys with only the scopes it needs:
   - `extensions:read`, `extensions:rename`, `extensions:state`
   - `voicemail:manage`
   - `schedules:read`, `schedules:write`
2. **Limit the key:**
   - Under *Extensions*, choose *Only extensions tagged* `room`. The key then can't see or change any other phone; it gets 403 `out_of_scope`.
   - Under *Allowed addresses*, add your PMS server's addresses.
3. **Check-in:** `POST /v1/extensions/{ext}/reset` with, for example:

   ```json
   { "display_name": "Jones, Ann", "class_of_service": "national",
     "clear_voicemail": true, "pin": { "generate": true } }
   ```

   The reply lists what changed and, with `pin.generate`, the new voicemail PIN, shown this once.
4. **Check-out:** the same call with:

   ```json
   { "display_name": "Room 2104", "class_of_service": "internal_only",
     "clear_voicemail": true, "reset_greeting": true, "pin": { "clear": true },
     "clear_forward": true, "clear_dnd": true, "cancel_scheduled_calls": true }
   ```

**What the reset call does:**
- A missing scope, an unknown class or a bad name refuses the whole request before anything changes.
- Each reset raises one `extension.reset` event, which never contains the PIN.
- It doesn't run as one database transaction, because deleted voicemail files can't be put back. If a step fails partway, send the same request again: every option is safe to repeat.
- To rename a phone without resetting it, use `PATCH /v1/extensions/{ext}`.
- The voicemail calls are also available on their own: `GET /v1/voicemail/{mailbox}`, `DELETE …/messages`, `PUT …/pin` and `DELETE …/greeting`.
- The full reference is the *API reference (OpenAPI)* link on the API keys page.

**A PMS that can't take webhooks** (behind the hotel's firewall, say): create a subscription with *Keep for an API key to read* instead of a connector, and give the PMS a key with `events:read` (one without the extension tag limit). It then fetches the events with `GET /v1/events?subscription=<id>&after=<cursor>&wait=30`, or keeps `GET /v1/events/stream` open. Events wait there for 14 days.

**PMS systems that don't speak REST:** many use an older interface protocol. Run a small bridge between that protocol and the API; it isn't part of CallSign.

## Call billing (optional)

- **Connector:** under Integrations, create one that points at your PMS or billing endpoint, with the sign-in it expects.
- **Subscription:** subscribe it to `cdr.created`, with *External calls only* on.
- **Pricing:** CallSign doesn't price calls. Each record carries the extension, the dialled number, the call class (local, domestic, international…), the billed seconds and the account code, and your PMS applies its own rates.

Not built yet: limiting a subscription to tagged extensions, and a `cdr:read` scope for pulling records instead of receiving them.

## Wake-up calls (optional)

- **Module:** turn on *Scheduled calls* for the tenant.
- **Front desk:** under *Scheduled Calls*, set a one-time, daily or weekday call.
- **PMS:** `POST /v1/extensions/{ext}/scheduled-calls`, for example:

  ```json
  { "purpose": "wakeup", "time": "07:00", "date": "2026-12-25",
    "confirm": true, "retries": 2, "retry_min": 5 }
  ```

- **Confirmation:** with `confirm`, the call asks the guest to press a key. An unanswered or unconfirmed call is retried. With `respect_dnd`, a call to a phone on do not disturb is skipped.
- **Guests:** add a feature code with the *Wake-up call* function, for example `*925`.
- **Late calls:** calls are rung in the tenant's time zone and survive restarts. A call more than 30 minutes late is marked missed instead of ringing at the wrong hour.
- **Reporting:** subscribe your connector to `schedule.*`. Your PMS then sees every call that is set, cancelled, completed or failed.

![Scheduled calls](../screenshots/tenant-wake-up-calls.png)

Not built yet: sending a missed wake-up call on to the front desk.

## Room-status and service codes (optional)

Add feature codes with the *Send a request to a connector* function, pointed at your PMS connector. For example:

| Code | Request name | Ask for digits first | When the caller hangs up |
|---|---|---|---|
| `*21` + digit | `room_status` | — | fire and forget |
| `*22` | `minibar` | item, quantity | wait, then speak the reply |
| `*23` | `housekeeping_request` | — | fire and forget |

The codes and request names are up to you, and your PMS decides what each request means. A request tells it which extension it came from.

## Click to call (optional)

Staff can call a room or a guest's number from the portal. A PMS can place the call itself with `POST /v1/calls`, with a key that has `calls:originate`. A key limited to `room` tags can only call from and to those phones.

## Guest messaging (optional)

- **Number:** turn on SMS for it and pick a messaging connector, either the system's or your own.
- **Delivery:** set the number's delivery to `webhook` or `both` if a guest-messaging app should handle the conversations.

## Voicemail transcripts (optional)

Turn on the transcription module and voicemail transcription. Use the system provider, or add your own key under Tenant Settings → Transcription.

## Moving from the old hospitality page

The old *Hospitality* page and its room list have been removed. When the upgrade first starts, it copies two things from each room to its linked extension:
- the tag `room`;
- the guest name, if there was one, as the display name.

Room types, floors, notes and check-in times aren't copied. The old `hotel_rooms` table is left in place, unused, so you can check it before dropping it by hand.
