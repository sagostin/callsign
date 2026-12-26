# CallSign roadmap

**Updated 2026-12-25.** The source of truth for what works is the feature matrix in [docs/FEATURE_PARITY_PLAN.md](docs/FEATURE_PARITY_PLAN.md) §3: each feature is marked ✅ works end to end, 🟡 partial, 🔲 UI or model only, or ❌ missing, with what is left. The order of work is §7 of the same file. This page is a summary; when the two disagree, the matrix wins.

The status pages this replaces (`GAP_STATUS.md` and the April roadmap) marked many things done that weren't, as `docs/REVIEW_2026-12-21.md` found. They are kept in `docs/old/` for history only.

## Built and checked since the December review

- **Calls:** outbound and emergency caller ID on every route; routes send the dialled number less their strip digits; calls to an extension ring all its devices and apps; unknown internal numbers get "doesn't exist"; call flow diagrams drawn from the tenant's configuration.
- **Fax:** receive into fax boxes, send with preview and retries, email to fax, fax detection on voice numbers, T.38 policy that learns, bridging to fax machines.
- **Messaging:** hardened webhooks and send queue, connectors with their own credentials, opt-outs and text limits, pictures and files, shared inboxes with members, personal numbers.
- **Speech and AI:** speech and language model profiles, voicemail and call recording transcripts, summaries, greetings that speak, live transcription with captions in the operator panel.
- **Integrations:** API keys and `/api/v1`, connectors, an event outbox with push and pull subscriptions, live call events (started, ringing, answered, held, resumed, transferred, ended), feature codes that call connectors, click-to-call, scheduled wake-up and reminder calls.
- **Sign-in:** sessions that can be ended, limits on guessing, two-step sign-in, single sign-on with OpenID Connect, SSO-only with emergency access admins.
- **Portal:** user sign-in with the full address, the web softphone (hold, transfer, decline), personal contacts, a directory, call history.
- **Devices:** tenant-safe device actions, phone status, a Lines & Keys editor, per-tenant provisioning secrets.
- **Operations:** nightly encrypted backups, off-site copies, a checked restore, per-tenant export and import; call quality reports.

## Deferred

- **Reseller tier, partner white-labelling and enforced licensing** (2026-12-25): not a priority now.
- **Screen pops to a CRM** (2026-12-25): after the softphone and portal were checked end to end; still not scheduled.

## Next candidates

- Attended transfers in live call events, and transfers made with feature codes.
- Rows still 🔲 in the matrix: call block, speed dials, bridges in the dialplan, E911 notification, firmware push, the log viewer.
- Settings inheritance for the modules beyond voicemail and ring time.
- Record on demand during a call; per-tenant languages and sound packs.

## Known open issues

- Restarting a SIP profile from FreeSWITCH (`sofia profile internal restart`) once left it stopped on the test stack because the port was still held. Restarts through the API worked throughout later testing, but this needs a deliberate check before the UI's restart button is trusted.
- Emergency numbers are one list for every country, and incoming caller IDs aren't rewritten to E.164 yet.
