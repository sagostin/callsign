# CallSign roadmap

**Updated 2026-12-30.** The source of truth for what works is the feature matrix in [docs/FEATURE_PARITY_PLAN.md](docs/FEATURE_PARITY_PLAN.md) §3: each feature is marked ✅ works end to end, 🟡 partial, 🔲 UI or model only, or ❌ missing, with what is left. The order of work is §7 of the same file. This page is a summary; when the two disagree, the matrix wins.

The status pages this replaces (`GAP_STATUS.md` and the April roadmap) marked many things done that weren't, as `docs/REVIEW_2026-12-21.md` found. They are kept in `docs/old/` for history only.

## Built and checked since the December review

- **Calls:** outbound and emergency caller ID on every route; routes send the dialled number less their strip digits; calls to an extension ring all its devices and apps; unknown internal numbers get "doesn't exist"; call flow diagrams drawn from the tenant's configuration.
- **Fax:** receive into fax boxes, send with preview and retries, email to fax, fax detection on voice numbers, T.38 policy that learns, bridging to fax machines.
- **Messaging:** hardened webhooks and send queue, connectors with their own credentials, opt-outs and text limits, pictures and files, shared inboxes with members, personal numbers.
- **Speech and AI:** speech and language model profiles, voicemail and call recording transcripts, summaries, greetings that speak, live transcription with captions in the operator panel.
- **Integrations:** API keys and `/api/v1`, connectors, an event outbox with push and pull subscriptions, live call events (started, ringing, answered, held, resumed, transferred, ended), transfer and record codes pressed during a call, feature codes that call connectors, click-to-call, scheduled wake-up and reminder calls.
- **Sign-in:** sessions that can be ended, limits on guessing, two-step sign-in, single sign-on with OpenID Connect, SSO-only with emergency access admins.
- **Portal:** user sign-in with the full address, the web softphone (hold, transfer, decline, record), installable as an app and ringing on every page, personal contacts, a directory, own statuses with notes that colleagues see, call history.
- **Devices:** tenant-safe device actions, phone status, a Lines & Keys editor, per-tenant provisioning secrets.
- **Routing:** ordered rules for system and tenant, tenants' own trunks, account codes, emergency routes, block lists, imported number lists, a view of the generated dial plan.
- **Domains:** a certificate for each tenant's domain, the browser phone and TLS phones on a standard install.
- **Operations:** nightly encrypted backups, off-site copies, a checked restore, per-tenant export and import; call quality reports.

## Deferred

- **Reseller tier, partner white-labelling and enforced licensing** (2026-12-25): not a priority now.
- **Screen pops to a CRM** (2026-12-25): after the softphone and portal were checked end to end; still not scheduled.
- **Outbound routing extras** (2026-12-30): not needed now.
  - Working out a tenant's local calling area in CallSign. Imported number lists do this today.
  - A different number list for each caller's location. Tags and a rule for each do this today.
  - A tenant's own recording that asks for a file number. The question itself works: a rule that takes any code puts what the caller keys in on the call record, unchecked.

## Next candidates

From the recheck of the matrix on 2026-12-30:

- **Call centre reports:** waits, abandoned calls and calls per agent over time. The queue figures in the API are wrong today.
- **Operator panel:** transfer, park, record and listen in.
- **Reports page:** use per extension, agent and number.
- **Permission groups:** admins who can manage only some things.
- **Extension limits:** calls at once and number of sign-ins.
- **Registrations:** a list for tenants, and signing a phone out.
- **Phones:** keys for a whole device profile.
- **Audio:** a phrase editor, and menus that speak with the chosen speech provider.
- **Ringing while the app is closed**, and multi-server.

Before any of these, a trial with a real carrier and real phones: [docs/TRIAL_CHECKLIST.md](docs/TRIAL_CHECKLIST.md).

## Known open issues

- Incoming caller IDs aren't rewritten to E.164 yet.
- SIP bans are recorded but not enforced until `SENTRY_BACKEND` is set to `nft` or `ipset`.
