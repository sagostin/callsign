---
date: 2026-06-25
scope: ui/ frontend audit
status: open — no implementation started
---

# Frontend Audit TODOs — 2026-06-25

Findings from a frontend-only review of `ui/src`. Backend (`api/`) was NOT reviewed.
Verified against current code at HEAD. Each item cites file:line and has a recommended fix.

## Summary

| Severity | Count | Impact |
|----------|-------|--------|
| **P0** Silent failures / dead features | 14 | Code looks wired but does nothing |
| **P1** Half-implementations / stubs | 21 | Partial logic, dead modals, console.warn stubs |
| **P2** UX gaps | 9 | Missing flows, dup code, no global handlers |
| **P3** Code quality | 8 | Dead state, no parallelism, leaked refs |
| **P4** Alert/confirm/prompt sweeps | 30+ files | Native dialogs instead of toast/modal |

---

## P0 — Silent Failures (fix first)

These look wired but actually do nothing — silent UX dead-ends.

- [ ] **#1 WebSocket notifications never connect** — `services/notifications.js:30,116` defines `initNotifications` and `connectWebSocket` but neither is ever called. Real-time call/voicemail/message alerts are dead. **Fix:** Call both from `App.vue` onMounted when token exists; call `disconnectWebSocket()` from `auth.logout`.
- [ ] **#2 `systemAPI.getChannels` does not exist** — `views/admin/Overview.vue:208` calls it on every dashboard load. Dashboard "Live Calls" silently fails. **Fix:** Add `getChannels: () => api.get('/system/channels')` to `services/api.js:710` (`systemAPI`) AND ensure backend serves `/api/system/channels` returning `{channels:[…]}`.
- [ ] **#3 SIP `registerer.register()` not awaited** — `services/sipService.js:393` → race condition where state may flip to REGISTERED before registration actually completes. **Fix:** `await registerer.register()`.
- [ ] **#4 SIP `RegistrationFailed` not handled** — `services/sipService.js:398`. Bad credentials or rejected registration leaves UI stuck at "connecting" forever. **Fix:** Add `case RegistererState.Rejected: state.connectionState = SipState.FAILED; state.error = 'SIP registration rejected'`.
- [ ] **#5 Softphone recording uses wrong UUID** — `views/user/Softphone.vue:320-336` calls `liveAPI.startRecording(activeCall.uuid)`. But on SIP.js originated/answered calls, `currentCall.id` is `Date.now().toString()` (`sipService.js:608,915`) — NOT the SIP UUID. Recording silently no-ops. **Fix:** Capture the real SIP session UUID (`session.sessionId` or `session.dialogId` in `setupSessionStateListener`) and store on `currentCall.uuid`.
- [ ] **#6 SIP ringtone never plays** — `services/sipService.js:931-941` (`playRingtone`) sets `ringtoneAudio.src = ''` with comment "will be silent — implement actual ringtone as needed". **Fix:** Ship a ringtone file, set `ringtoneAudio.src = '/sounds/ringtone.wav'`. Also request browser notification permission on user gesture.
- [ ] **#7 Queue list always empty** — `layouts/UserLayout.vue:296` reads `response.data.data || []`. Axios interceptor at `services/api.js:36-49` already auto-unwraps `{data:…}` envelopes, so `response.data` IS the array. The second `.data` is undefined → list is always empty. **Fix:** Change to `response.data || []`.
- [ ] **#8 Search bar has no v-model** — `layouts/UserLayout.vue:110-113`. The input is not bound to a ref; pressing Enter does nothing. **Fix:** Add `v-model="searchQuery"` + handler.
- [ ] **#9 Status pill only updates locally** — `layouts/UserLayout.vue:241-257` (`setStatus`/`setCustomStatus`/`setPresetStatus`). Never persists. **Fix:** POST to `/api/extension/portal/status` (or use `extensionPortalAPI` if added) on each change.
- [ ] **#10 Voicemail section has no Save button** — `views/user/UserSettings.vue:244-316`. User edits PIN/transcription/emailEnabled/greetingType but nothing persists. **Fix:** Add `<button @click="saveVoicemail">` and wire `saveVoicemail()` (which already exists at line 661 — but it never receives user input because no save button exists).
- [ ] **#11 Photo upload sets base64 only** — `views/user/UserSettings.vue:705-730` (`handlePhotoUpload`). Stores dataURL in `profile.avatar` — lost on refresh, never sent to API. **Fix:** Upload via `FormData` POST to `/api/extension/portal/avatar` (or similar) — confirm endpoint with backend team.
- [ ] **#12 `follow_me_enabled` → `callWaiting` is wrong** — `views/user/UserSettings.vue:584`. These are different concepts; either rename the UI field or ask backend to add `call_waiting_enabled`. **Fix:** Use the correct backend field; if it doesn't exist, log a TODO and hide the toggle.
- [ ] **#13 `refreshProfile` on 401 doesn't redirect** — `services/auth.js:127-139`. Clears auth but leaves user on dead page. **Fix:** Add `window.location.href = '/login'` after clear.
- [ ] **#14 Dead Forgot Password link** — `views/auth/Login.vue:50`. `<a href="#">Forgot Password?</a>` no handler. **Fix:** Either add `/forgot-password` route + view, or remove the link.

---

## P1 — Half-Implementations

Partial logic, dead modals, console.warn stubs.

- [ ] **#15 SIP click-to-call short-circuits** — `services/sipService.js:616-620`. `call()` returns false with no backend `devicesAPI.dial` call when bound device is non-softphone. Softphone.vue:381 already handles this — but `sipService.js` should too. **Fix:** Route to `devicesAPI.dial(deviceId, number)` when bound to hardware.
- [ ] **#16 Attended transfer not implemented** — `views/user/Softphone.vue:175-178` shows Attended/BLIND tabs, but `sip.transfer()` (sipService.js:878) and `executeTransfer` (Softphone.vue:423) only do blind REFER. **Fix:** Implement attended transfer (hold + new call + merge). Larger feature.
- [ ] **#17 `takeCallControl` is a stub toast** — `views/user/Softphone.vue:277-279`. **Fix:** Either implement or remove the button.
- [ ] **#18 `formatTimeAgo` returns "Yesterday" forever** — `views/user/Softphone.vue:470-475`. Anything > 1 day shows "Yesterday". **Fix:** Add ranges: "Xd ago", "Last week", "MMM D".
- [ ] **#19 `dialRecent` doesn't auto-dial** — `views/user/Softphone.vue:477-479`. Clicking a recent call only fills the number, doesn't place the call. Inconsistent with `dialNumber` (line 159). **Fix:** Call `makeCall()` after setting `number`.
- [ ] **#20 `fetchAvailableTenants` is a no-op for tenant_admins** — `services/auth.js:181-185`. TopBar tenant dropdown will be empty. **Fix:** Either populate the user's own tenant, or hide the dropdown for tenant_admins.
- [ ] **#21 `impersonate` has no caller** — `services/auth.js:209-218`. Function exists but is never invoked. **Fix:** Wire from system admin "Impersonate" buttons in Tenants view, or delete.
- [ ] **#22 UserConferences — 5 "coming soon" stubs** — `views/user/UserConferences.vue:382,386,390,394,398` (startMeeting, editMeeting, cancelMeeting, playRecording, viewDetails). **Fix:** Either implement scheduled meeting backend endpoints or hide the "Scheduled" tab.
- [ ] **#23 Voicemail greeting upload/record/play are stubs** — `views/user/UserSettings.vue:733-743`. `voicemailAPI.uploadGreeting` exists in `api.js:393` but is never called. **Fix:** Wire `uploadGreeting` to FormData upload; `recordNewGreeting` to MediaRecorder API; `playCurrentGreeting` to actual audio fetch.
- [ ] **#24 2FA toggle is dead** — `views/user/UserSettings.vue:433-438`. Just a checkbox, no setup flow, no persistence. **Fix:** Add 2FA setup wizard (QR code + verify) OR hide the toggle until backend supports it.
- [ ] **#25 Ring-order drag not sent to backend** — `views/user/UserSettings.vue:137-145,642-659`. `saveCallHandling` sends 6 fields, none include `callHandling.devices`. Order lost on save. **Fix:** Call `extensionsAPI.reorderCallRules(extId, deviceIds)` after save (method exists at `api.js:149` but is unused).
- [ ] **#26 Profile status not in save payload** — `views/user/UserSettings.vue:52,625-640`. Status select binds to `profile.status` but `saveProfile` doesn't send it. **Fix:** Add `status: profile.value.status` to updateSettings call.
- [ ] **#27 `state.sipCredentials` is dead state** — `services/auth.js:11,60,124`. Stored in localStorage, never read again. Softphone uses `provisionWebClient` instead. **Fix:** Remove the field, or use it.
- [ ] **#28 `switchTenant` does full page reload** — `services/auth.js:191-207`. Uses `window.location.href` which reloads everything. **Fix:** Use SPA navigation + axios interceptor will pick up new tenantId header.
- [ ] **#29 `Contacts.vue` uses `prompt()`** — `views/user/Contacts.vue:202-214`. Native `prompt()` for adding contact. **Fix:** Open a proper modal.
- [ ] **#30 `History.vue` uses `prompt()`** — `views/user/History.vue:285`. Same. **Fix:** Modal.
- [ ] **#31 Routing — explicit "not implemented" stubs** — `views/admin/Routing.vue:628-629`. `editNumber` and `viewNumberStats` are `console.warn`. **Fix:** Implement or remove the buttons.
- [ ] **#32 Phrases — upload/record/download have no handlers** — `views/system/Phrases.vue:134,182,249,250`. Upload and Save buttons have no `@click`. Download is `console.log`. Delete only filters local array. **Fix:** Wire all to `audioLibraryAPI.upload` etc., OR re-enable phrases routes in `router.js:162-164` after backend is ready.
- [ ] **#33 Bridges — `extensionsAPI.listBridges` returns system-wide data to tenant admins** — `views/admin/Bridges.vue:39`. Hits `/system/bridges` which is NOT tenant-scoped. Privacy bug. **Fix:** Use `extensionsAPI.list({type:'bridge'})` (fallback) and ensure backend filters by tenant.
- [ ] **#34 `recordingsAPI.streamUrl` doesn't pass auth** — `views/user/History.vue:235`. The `<audio>` URL has no JWT. **Fix:** Append `?token=` like `Voicemail.vue:179` does.
- [ ] **#35 UserSettings 2FA toggle — already in P0 list as #24. Remove duplicate if found.**

(Actual duplicate count after dedup: P1 has 20 unique items.)

---

## P2 — UX Gaps

- [ ] **No "Remember me" toggle** — `views/auth/Login.vue`. **Fix:** Add checkbox + extend JWT expiry on success.
- [ ] **AdminLogin is 95% duplicate of Login** — `views/auth/AdminLogin.vue`. **Fix:** Refactor Login.vue to accept a `mode` prop ("admin" | "user").
- [ ] **No SSO/OIDC entry point** — neither login surface offers SSO. **Fix:** Add OAuth button group; confirm IdP support with backend team.
- [ ] **NotificationCenter actions only set for generic type** — `services/notifications.js:174-235`. Click on call/voicemail/message notifications just marks read — no navigation. **Fix:** Add navigation actions: call → `/call-history/{id}`, voicemail → `/voicemail`, message → `/messages`.
- [ ] **No global error handler in App.vue/main.js** — `main.js` is 7 lines, no `app.config.errorHandler`. **Fix:** Add global handler that toasts unexpected errors.
- [ ] **No auth hydration on app start** — `App.vue:20` just provides Toast. **Fix:** On mount, call `auth.refreshProfile()` to validate token and load user.
- [ ] **Quick-transfer is only first 5 extensions** — `views/user/Softphone.vue:530`. **Fix:** Add a typeahead search with full directory.
- [ ] **No recent-call detail panel** — `views/user/Softphone.vue:148-163`. **Fix:** Open History.vue detail panel on click instead of just dialing.
- [ ] **White-label branding is badge-only** — `views/auth/Login.vue:53-55`. **Fix:** Apply `tenantSettingsAPI.getBranding()` colors/logo to the login surface.

---

## P3 — Code Quality

- [ ] **`ringtoneAudio` is orphaned** — `services/sipService.js:152`. Created in `setupAudioElements` but never given a src; `setRemoteAudioElement` overwrites `remoteAudio`. **Fix:** Remove the unused element, or actually use it.
- [ ] **`loginAllQueues` is sequential and has no rollback** — `layouts/UserLayout.vue:341-352`. **Fix:** `Promise.allSettled` + surface failures.
- [ ] **`setAgentStatus` only mutates local ref** — `layouts/UserLayout.vue:337-339`. **Fix:** POST to `queuesAPI.pauseAgent`/`unpauseAgent`.
- [ ] **`voicemailSettings.hasCustomGreeting` never set from API** — `views/user/UserSettings.vue:540`. **Fix:** Load from backend on `loadSettings`.
- [ ] **`api.js` auto-unwrap may swallow `data: null` from backend** — `services/api.js:47-49`. Replaces null with `[]`. Could mask real bugs. **Fix:** Only replace null on list-shaped responses (heuristic on `response.config.url`).
- [ ] **`useSipService()` returns a new instance per call** — `services/sipService.js:1046-1054`. Per-component state, no global. **Fix:** Document this as intentional or hoist to a singleton.
- [ ] **Voicemail `playMessage` token leaks via URL** — `views/user/Voicemail.vue:179`. Token appears in referrer logs, browser history. **Fix:** Use a short-lived signed URL or fetch+blob.
- [ ] **`api.js:710` `getChannels` is a NEW addition needed** — already covered in P0 #2.

---

## P4 — Alert / Confirm / Prompt Sweeps

~30+ files use native `alert()` / `confirm()` / `prompt()` instead of toast/modal.

`SystemRoutes.vue` (18×), `SystemUsers.vue` (9×), `MessagingProviders.vue` (10×), `SystemGateways.vue` (5×), `SystemSecurity.vue` (2×), `TenantProfiles.vue` (3×), `SipProfiles.vue` (1×), `ConferenceProfiles.vue` (4×), `ProvisioningTemplates.vue` (2×), `FirmwareUpdates.vue` (2×), `SystemStreams.vue` (2×), `Hospitality.vue` (2× prompt), `Contacts.vue` (2× prompt), `History.vue` (1× prompt), `Conferences.vue` (3×), `ConferenceConsole.vue` (1×), `Routing.vue` (4×), `IVR.vue` (3×), `Queues.vue` (1×), `TimeConditions.vue` (2×), `Toggles.vue` (1×), `WakeUpCalls.vue` (1×), `Devices.vue` (2×), `MusicOnHold.vue` (1×), `SpeedDials.vue` (1×), `CallBroadcast.vue` (1×), `CallBlock.vue` (1×), `Recordings.vue` (1×), `VoicemailBoxes.vue` (1×), `FaxServer.vue` (1×), `LocationManager.vue` (1×), `AIGreetings.vue` (1×), `DeviceProfiles.vue` (1×), `ExtensionProfiles.vue` (1×), `MessagingNumbers.vue` (1×), `IVRMenuForm.vue` (1×), `Extensions.vue` (1×), `GlobalDialPlans.vue` (1×), `Bridges.vue` (1×), `BridgeForm.vue` (1×), `DeviceTemplates.vue` (1×), `SystemRecordings.vue` (1×), `Phrases.vue` (1×), `Voicemail.vue` (1×).

**Fix:** Create a `useConfirm()` composable using a modal component; create a `usePrompt()` composable; replace all `alert()` with `inject('toast').error()`.

---

## New Findings (during deep-dive)

These were uncovered while writing the softphone/portal/login deep-dive and were not in the original severity report:

- [ ] **`/system/phrases` route is disabled in `router.js:150-152,162-164`** but `views/system/Phrases.vue` exists and `SystemMedia.vue` still references a Phrases tab. Either re-enable routes or remove the orphan view + commented-out tab.
- [ ] **SystemSettings cluster management TODO** — `views/system/SystemSettings.vue:207`. Empty placeholder.
- [ ] **CDR hardcoded extensions list** — `views/admin/CDR.vue:252`. Should fetch from `/api/extensions`.
- [ ] **MusicOnHold hardcoded rates** — `views/admin/MusicOnHold.vue:300`. Codec-like values.
- [ ] **TenantProfiles channels-vs-devices workaround** — `views/system/TenantProfiles.vue:151,167`. Backend semantic mismatch.

---

## Notes

- Backend `/api/system/channels` endpoint may need to be added — confirm with backend team.
- `call_waiting_enabled` field on backend may not exist — confirm.
- Photo upload endpoint may not exist — confirm.
- 2FA endpoints do not exist on backend — confirm or hide toggle.
- This doc is for triage; do NOT start implementation without triage review.