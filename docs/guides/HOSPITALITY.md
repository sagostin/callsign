# Guide: using CallSign for a hotel or other lodging — draft

**Status:** draft, written against the designs in `docs/INTEGRATIONS_DESIGN.md`, `docs/MESSAGING_CONNECTORS_DESIGN.md` and `docs/SPEECH_PROVIDERS_DESIGN.md`. None of these are built yet. Update this guide once they ship.

CallSign has no hotel mode. A hotel switches on the generic capabilities it needs. This guide shows **one way** to set them up. Each section stands on its own, so leave out any you don't need; they don't depend on each other unless a section says so.

## Room phones

- **Create the extensions:** one per room, with bulk create from a number range. Label them with a tag of your choice, for example `room`. The tag only lets you select those extensions in the steps below; CallSign gives it no meaning of its own.
- **Outbound calling:** give room extensions a restricted class of service (internal calls only, or local only). Change it at check-in if guests may dial out.
- **Display name:** for example "Room 2104". Your property management system (PMS) can rename it to the guest's name at check-in (see *PMS integration*).

## Voicemail without a PIN on the room phone (optional)

Set `voicemail.pin_from_own_endpoint = skip` on the tagged extensions. The room's own phone then reaches its messages with `*97` and no PIN. Any other phone still needs the PIN. "Own phone" comes from how the phone signed in, not from its caller ID.

## PMS integration (optional)

1. **API key:** create one in Tenant Settings → API keys with only these scopes:
   - `extensions:read`, `extensions:rename`, `extensions:state`
   - `voicemail:manage`
   - `schedules:write`
   - `cdr:read`, if the PMS pulls call records instead of receiving them
2. **Limit the key:** constrain it to extensions tagged `room`, and to your PMS server's IP addresses.
3. **Check-in:** `POST /v1/extensions/{ext}/reset` with these options:
   - the guest's display name
   - `class_of_service: "local"`
   - `clear_voicemail: true`
4. **Check-out:** the same call with:
   - the room's default name
   - `internal_only`
   - `clear_voicemail`, `reset_greeting`, `clear_forward`, `clear_dnd` and `cancel_scheduled_calls`
5. **FIAS or another non-REST protocol:** if your PMS speaks one, run a bridge between it and the API (see section 9 of the integrations design).

## Call billing (optional)

- **Connector:** create one pointing at your PMS or billing endpoint, with the auth it expects.
- **Subscription:** subscribe to `cdr.created`, filtered to extensions tagged `room` with `external_only: true`.
- **Pricing:** each record carries the classification (local, long distance, international…), the billed seconds and an account code. Your PMS applies its own tariffs; CallSign doesn't price calls.

## Wake-up calls (optional)

**Available today:** the front desk schedules one-time, daily or weekday wake-up calls under *Wake Up Calls* (or the *Hospitality* page), backed by `/api/wakeup-calls`. They are stored in the database and rung by the API's scheduler at the right time in the tenant's time zone, so they survive restarts; a call more than 30 minutes late (FreeSWITCH or the API down) is marked missed instead of ringing at the wrong hour. The guest hears the stock "this is your wake-up call" prompt. Confirmation, retries and escalation below are still design.

| Room status | Wake-up calls |
|---|---|
| ![Hospitality room status](../screenshots/tenant-hospitality.png) | ![Wake-up calls](../screenshots/tenant-wake-up-calls.png) |

**Planned:**

- **Module:** turn on `scheduled_calls`.
- **Set by the front desk or the PMS:** `POST /v1/extensions/{ext}/scheduled-calls` with `purpose: "wakeup"` and `confirm: true`. Set the retries as you like, and an escalation destination such as the front desk.
- **Set by guests:** add a `schedule.wakeup` feature code, for example `*925`.
- **Reporting:** subscribe to `schedule.*` so the PMS sees every wake-up that is set, confirmed or missed.

## Room-status and service codes (optional)

Add `integration.request` feature codes that point at your PMS connector. For example:

| Code | `request_key` | Collect | Mode |
|---|---|---|---|
| `*21` + digit | `room_status` | — | fire and forget |
| `*22` | `minibar` | item, quantity | wait, then speak the reply |
| `*23` | `housekeeping_request` | — | fire and forget |

The codes and keys are up to you. Your PMS decides what each `request_key` means.

## Guest messaging (optional)

- **Numbers:** turn on SMS for a number and pick a messaging connector: the system's, or your own.
- **Delivery:** set the number's delivery to `webhook` or `both` if a guest-messaging app should handle the conversations.

## Voicemail transcripts (optional)

Turn on the `transcription` module and voicemail transcription. Use the system provider, or add your own key under Tenant Settings → Transcription.
