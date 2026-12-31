# Two-factor sign-in and single sign-on — 2026-12-25

**Status:** design, with steps S1 (sessions), S2 (authenticator codes), S3 (requiring 2FA), S4 (OIDC sign-in) and S5 (SSO only) built on 2026-12-25. This is the SSO/2FA item of `FEATURE_PARITY_PLAN.md` step 10 (beyond parity).

## 0. Summary

- Accounts get a second factor: a code from an authenticator app (TOTP, RFC 6238), with one-time recovery codes. A tenant can require it for its admins or for everyone, and the system can require it for system admins.
- Tenants can sign their people in through their own identity provider with OpenID Connect: Microsoft Entra ID, Google Workspace, Okta, or any other OIDC provider. A tenant can then turn password sign-in off, apart from named break-glass admins.
- Neither can be built safely on today's sign-in, which can't end a session. So the first step is **server-side sessions**: every token names a session row that can be revoked, and sign-in attempts are limited.
- No new Go or npm dependency is needed, except possibly one for drawing the QR code (section 4.3). SAML and passkeys would each need one, so they are later steps that need your decision (section 8).

## 1. Sign-in as it is today

Checked in the code on 2026-12-25.

| | |
|---|---|
| Sign-in paths | `POST /auth/login` (users), `/auth/admin/login` (system and tenant admins), `/auth/extension/login` (an extension's web password, for the phone portal). The tenant comes from the request's domain. |
| Token | An HS256 JWT signed with `JWT_SECRET`, valid for `JWT_EXPIRATION_HOURS` (24). Its claims are user, role, tenant and extension. Nothing is stored on the server. |
| Logout | `POST /auth/logout` does nothing ("handled client-side"). A copied token keeps working until it expires. |
| Refresh | `POST /auth/refresh` issues a new 24-hour token for any valid one, so a stolen token can be kept alive for ever. Extension tokens can't refresh at all (user 0 isn't found). |
| Changes that don't take effect | Changing a password, deleting a user, changing their role or tenant, or turning a tenant off leaves their tokens valid, with the old role, until they expire. |
| Who checks tokens | `middleware.RequireAuth` (the Bearer header), `HandleWebSocket` (the `token` query value) and the notification and console WebSocket managers. The last two parse JWTs themselves (`notification_ws.go:178`, `console_ws.go:123`). |
| Storage | The UI keeps the token in `localStorage`. |
| Guessing | Nothing limits failed sign-ins. API keys have a rate limiter (`middleware/apikey.go`); the sign-in routes don't. |
| Accounts | `User` has no on/off switch: removing access means deleting the user. |

## 2. Step S1: sessions

Every token names a session in the database, so a session can be ended and the API can see who is signed in where.

- **The model.** `AuthSession`:
  - who it belongs to: user ID, or extension ID for a portal sign-in;
  - tenant;
  - how it started: `password`, `password+totp`, `sso`, or `sso+mfa`;
  - the client's address and user agent;
  - created, last seen, expires, and revoked (with why).
- **The token** gets a `sid` claim. `VerifyToken`, the single check every path uses, refuses a token whose session is revoked or expired. The two WebSocket managers call `VerifyToken` instead of parsing JWTs themselves.
  - The check is cached in memory for about 30 seconds, so it adds no query per request. A revocation takes effect within that time, and immediately on the API instance that revoked it.
- **Lifetimes:**
  - The access token lives 15 minutes.
  - The session lives 12 hours with no activity, and at most 7 days. Both are settings.
  - `/auth/refresh` renews the token while the session is alive and refuses once it isn't. The UI already refreshes; it will do so before the token runs out.
  - Extension sessions can refresh too.
- **What ends sessions:**
  - logout (this session);
  - a password change (the user's other sessions);
  - deleting a user, or changing their role or tenant (all of theirs);
  - turning a tenant off (everyone in it);
  - an admin's "Sign out everywhere" for a user.
- **Pages:**
  - My account: "Where you're signed in", listing each session's device, address and last use, with a button to end it.
  - Users page: "Sign out everywhere" for a user.
- **Limiting guesses.** Failed sign-ins are counted per account and per client address:
  - After 5 failures in 15 minutes, that account waits before the next attempt, with the wait growing to 15 minutes.
  - After 30 failures from one address, the address waits.
  - The error says to wait, without saying whether the account exists.
  - The audit log records each lock.
  - The same counters cover the second-factor step in S2.
- **Switching accounts on and off.** `User.Enabled` (default on) lets an admin cut access without deleting the account. Turning it off ends the user's sessions.
- **Upgrade.** Tokens issued before the upgrade have no `sid`. They are refused, so everyone signs in again once.

## 3. Step S2: authenticator codes

- **Codes.** TOTP as in RFC 6238: HMAC-SHA1, 6 digits, a 30-second step. This is what Google Authenticator, Microsoft Authenticator, 1Password, Authy and others use.
  - It's about 40 lines on `crypto/hmac`, so it needs no library.
  - A code from the step before or after is accepted too, to allow for clock drift.
  - Each code works once: the last step used is stored.
- **The model.** `MFAFactor`:
  - who it belongs to: user or extension;
  - its type: `totp` (with room for `webauthn` later);
  - the secret, sealed with `models.SealSecret` like other credentials;
  - confirmed at, last used step, and a name ("Phone").
- **Recovery codes.** `MFARecoveryCode`: 10 codes, stored as hashes, each usable once. They are shown once, when 2FA is set up, and can be made again, which voids the old set.
- **Setting it up** (My account → Two-step sign-in):
  1. The server makes a secret and returns an `otpauth://totp/CallSign:<user>?secret=…&issuer=CallSign` URI.
  2. The page shows it as a QR code (section 4.3), with the key as text for typing.
  3. The person enters a code from their app, which confirms the factor.
  4. The recovery codes are shown, once.
  - Turning 2FA off needs a current code or the password.
- **Signing in:**
  1. With a correct password and a confirmed factor, the sign-in routes return `{"mfa_required": true, "challenge": "<token>"}` and no session.
  2. The challenge lasts 5 minutes, is good only for `POST /auth/mfa/verify`, and is tied to the account.
  3. `/auth/mfa/verify` takes the challenge and a code (or a recovery code), then creates the session with method `password+totp`.
  - Failed codes count against the S1 limits.
  - Signing in with a recovery code emails the person and records it in the audit log.
- **Admins:**
  - A tenant admin can reset a user's 2FA (removing their factor and recovery codes, and ending their sessions), and a system admin can reset anyone's. Each reset is audited.
  - The Users page shows who has 2FA.
  - Self-service help is limited to recovery codes: an admin can't read or set anyone's codes.
- **Extension portal sign-ins** get the same 2FA, set up from the portal's settings page. A phone's SIP registration is not affected.

## 4. Step S3: requiring 2FA

- **Settings**, using the settings layers:
  - `auth/require_mfa`, at tenant scope: off, admins, or everyone.
  - `auth/require_mfa_system_admins`, at system scope: off or on. Its default is **on** for new installs, and off on upgrade, with a setup checklist item.
- **People without a factor yet,** when 2FA is required:
  - They can still sign in with their password.
  - The session they get can reach only My account → Two-step sign-in, sign-out and `/auth/me`; every other route returns "Set up two-step sign-in first".
  - Once they confirm a factor, the session has full access. This avoids a separate grace-period mechanism. An admin can still reset them to repeat it.
- **SSO sessions** count as two-factor when the provider says so (section 5, `amr`), or always if the tenant chooses to trust its provider for this.
- **The checklist and the tenant dashboard** say how many admins and users still have no second factor.

### 4.3 The QR code

The UI has no QR library, and Go's standard library has no QR encoder. The options:

1. A small QR library: for example `qrcode` on npm (MIT) in the UI, or `github.com/skip2/go-qrcode` (MIT) in the API, returning a PNG. **This is a download and needs your OK.**
2. Write a QR encoder: byte mode, error-correction level M, versions up to 10, about 400 lines plus tests. That is possible, but it's code that is easy to get subtly wrong.
3. No QR code: show the key and the link, which authenticator apps accept, but which is clumsy on a phone.

The recommendation is option 1, in the API, so the secret never needs to reach a third-party script.

## 5. Step S4: single sign-on with OpenID Connect

- **Identity providers.** `IdentityProvider`, set up per tenant (Tenant Settings → Sign-in). The system can have one too, for system admins.
  - **Connection:** a name, and a type (Entra ID, Google Workspace, Okta, or generic OIDC; the type only fills in the defaults). The issuer URL, client ID and client secret (sealed).
  - **Who may sign in:** the allowed email domains, and on/off.
  - **What happens to new people:** `match_only` (sign in only as an existing user with the same email) or `create` (create them as users on first sign-in).
  - **Roles:** a group claim mapping ("members of `callsign-admins` are tenant admins"). Off by default.
- **The flow:** the authorization code flow with PKCE (RFC 7636), `state` and `nonce`.
  1. The sign-in page asks `GET /auth/sso/options?domain=…` which providers the tenant has, and shows "Sign in with <name>".
  2. `GET /auth/sso/:id/start` stores the state, nonce and code verifier for 10 minutes and redirects to the provider.
  3. `GET /auth/sso/callback` checks the state, exchanges the code (from the server, with the secret), and validates the ID token:
     - its signature against the provider's JWKS (RS256 or ES256, using `golang-jwt` with keys from the JWKS);
     - `iss`, `aud`, `azp`, `exp` and `nonce`;
     - `email_verified` where the provider sends it.
  4. It maps the person to a user, creates the session (method `sso`, or `sso+mfa` when `amr` includes `mfa` or `otp`), and redirects to the UI with a one-time code in the URL fragment.
  5. The UI swaps that code for the token with `POST /auth/sso/exchange`, so the token never appears in a URL or a server log.
- **Discovery.** `/.well-known/openid-configuration` and the JWKS are fetched through the egress guard (tenant-configured URLs), cached, and fetched again when a token names an unknown key.
- **Provider quirks** (to check against current documentation when this step starts):
  - **Entra ID:** a single-tenant issuer is `https://login.microsoftonline.com/<tenant-id>/v2.0`. The "common" endpoint's issuer has a `{tenantid}` placeholder, which has to be matched against the token's `tid`. The email may be in `email` or `preferred_username`.
  - **Google:** `hd` names the Workspace domain and must be checked against the allowed domains. `email_verified` is sent.
  - **Okta:** standard.
- **Requiring SSO.** `auth/password_sign_in` at tenant scope: allowed, or SSO only.
  - With SSO only, password sign-in is refused for the tenant's users, apart from the admins marked "break-glass" on the Users page (at least one is kept).
  - Password reset is refused too, since it would be a way around SSO.
  - Extension portal sign-ins are unchanged unless the tenant also turns those off.
- **Ending access.** Turning a user off in the provider doesn't reach CallSign until their session ends (at most its 12-hour idle time). SCIM provisioning (section 8) would close that gap.

## 6. Privacy and records

- **Audit log:** every sign-in, 2FA change, reset, recovery code use, lock and SSO sign-in, with the address and user agent. Never a code, secret or token.
- **Retention:** sessions are kept 30 days after they end, then purged, like other short-lived rows.
- **The provider's ID token** isn't stored. Only the subject (`sub`) is kept, linking the user to their provider identity, so a changed email doesn't make a new account.

## 7. Order of work

1. **S1. Sessions:** the session model, `sid` in tokens, every check through `VerifyToken`, refresh and revocation, and limits on guessing. Also `User.Enabled`, and the "Where you're signed in" and "Sign out everywhere" pages.
   > **Built 2026-12-25** (`models/auth_session.go`, `middleware/session.go`, `middleware/signin_limit.go`, `handlers/signin.go`).
   > - **Tokens:**
   >   - Every token names an `AuthSession` (`sid`) and lasts 15 minutes.
   >   - `VerifyToken` checks the session and is the only check: requests, the `/api/ws` hub, notifications and the console all use it. The two WebSocket managers no longer parse tokens themselves.
   >   - The router and handlers share one auth instance, so they share one limiter and one cache.
   >   - Expiry is required, and checked against the middleware's clock.
   > - **Sessions:**
   >   - A session ends after 12 hours unused and 7 days at most: `sign_in.session_idle_hours` and `sign_in.session_max_days`, set at system scope on the system Settings page.
   >   - An extension's session on a device that rings while the app is closed has only the limit in days (2026-12-30), unless `sign_in.keep_for_closed_calls` is off. Administrators' always end when unused.
   >   - Use counts at most once a minute, when the 30-second cache is refilled from the database.
   >   - An end takes effect at once on the instance that made it (listeners on `models.OnSessionsRevoked`, which also close that session's notification and console sockets). Elsewhere it takes effect within 30 seconds.
   >   - Ended sessions are purged hourly once they are 30 days old.
   > - **Refresh:**
   >   - `POST /auth/refresh` is now a public route. It takes an expired token, as long as its signature is good and its session is alive.
   >   - It reads the account again, so a new role or name applies. It refuses, and ends the session, for an account that's turned off or an extension that has lost the portal.
   >   - Extension sessions refresh too.
   >   - The UI renews the token when it has under 5 minutes left (checked every minute and when the tab comes back), and once on a 401. Until now the UI looked for a `refreshToken` that nothing ever set, so it never renewed.
   > - **What ends sessions:**
   >   - sign-out;
   >   - your own password change (your other sessions; this one stays);
   >   - an admin changing a user's password, role, tenant or permissions, or turning them off;
   >   - deleting a user;
   >   - turning a tenant off, or deleting it;
   >   - an extension turned off, losing portal access, getting a new web password, or deleted;
   >   - a portal password change (that extension's other sessions);
   >   - "Sign out everywhere" (`POST /users/:id/sessions/end`) and "Sign out" on a session in the list (`GET /auth/sessions`, `DELETE /auth/sessions/:id`, `POST /auth/sessions/end-others`).
   > - **Guessing:**
   >   - Each sign-in route counts failures per account name (with its domain and route) and per address. After 5 failures in 15 minutes, the next try waits 30 s, then 1 min, doubling up to 15 min. 30 failures from one address make it wait out the window.
   >   - The answer is a 429 with `Retry-After` and the same message whether or not the account exists.
   >   - Pauses are written to the audit log, and so is every successful sign-in.
   >   - Counts are kept in memory, per API instance.
   > - **Accounts:**
   >   - `User.Enabled` (on by default; existing users stay on). A turned-off account can't sign in ("This account is turned off") and loses its sessions.
   >   - An admin can't turn themselves off.
   > - **Pages:**
   >   - **My account** (user menu, for system and tenant admins): change password, and "Where you're signed in". Admins had no account page before.
   >   - The phone portal's settings show the same sign-in list, where a placeholder said the endpoint didn't exist.
   > - **Upgrade:** tokens from before have no session and are refused, so everyone signs in once more.
   > - **Tested:**
   >   - **The middleware, against SQLite:** tokens end with their session; tokens without a session or with another secret are refused; an end on another instance is seen within the cache time; refresh works from an expired token, picks up a role change and keeps a used session past 12 hours, but not past 7 days; idle sessions end; turned-off users and extensions can't refresh; a session can't be borrowed by another subject; the purge; and the limiter (thresholds, doubling, the cap, other accounts, success, the window, a busy address).
   >   - **The handlers, end to end:** sign-in to the session list, refresh, ending another session, a password change keeping only this session, sign-out, audit rows, admin sign-out everywhere, role change and turning off (a name change keeps sessions), turning yourself off refused, and the guessing limits, including that the right password waits too.
   >   - That test found a bug before it shipped: the limit answered 429 but then signed the request in anyway, because `c.JSON` returns nil.
   > - **Not covered:**
   >   - **The UI has no user-management page.** `views/admin/Users.vue` and `views/system/SystemUsers.vue` aren't routed, so "Sign out everywhere" and the on/off switch work through the API only. Users.vue now sends `enabled` and has the button, ready for when it's routed, but its create form sends fields the API doesn't take.
   >   - **There is no endpoint to complete a password reset.** `POST /auth/password/reset` makes a token and emails it, but nothing uses the token. When that endpoint is built, it should end all of the user's sessions.
   >   - **The general `/api/ws` hub** checks the session when it connects, but its connections aren't closed when the session ends.
   >   - Not yet checked in the browser on the test stack (Docker is still failing).
2. **S2. Authenticator codes:** TOTP, recovery codes, setup, the two-step sign-in, and admin reset, for users and extension portal sign-ins. This includes the QR decision (section 4.3).
   > **Built 2026-12-25** (`utils/totp`, `models/mfa.go`, `handlers/mfa.go`; UI: `components/account/TwoStepSetup.vue` and `TwoStepCode.vue`).
   >
   > What it does:
   >   - TOTP is on the standard library, checked against RFC 6238's test values. Codes from one step either side are accepted, and each step works once, even for two requests at the same moment.
   >   - Recovery codes are 10 × `xxxxx-xxxxx` from an alphabet without look-alikes, stored as bcrypt hashes, and accepted with or without the dash in any case.
   >   - Setup asks for the password again. A second setup replaces the first app ("Use a different phone"). Turning 2FA on signs the account out everywhere else, since those sign-ins had no second step.
   >   - Turning it off and making new codes both need the password. The design allowed a code instead; the password is simpler and is what the other account changes ask for.
   >   - The challenge is a 5-minute HS256 token with its own issuer, so it's never accepted as an access token. Wrong codes count against the same per-account and per-address limits as wrong passwords.
   >   - A recovery code sign-in is audited and emails the person: a user's email, or an extension's voicemail email address.
   >   - Admins reset 2FA from the extension page (which shows whether it's on) and from the Users page. A reset ends the sessions and is audited.
   >
   > Not yet:
   >   - No QR code: the setup shows the key and an `otpauth://` link, pending the library decision in section 4.3.
   >   - No routed page lists users, so "the Users page shows who has 2FA" waits for it.
   >   - Not yet checked in the browser on the test stack.
3. **S3. Requiring 2FA:** the settings, the setup-only session, the checklist item, and the default on for system admins of new installs.
   > **Built 2026-12-25** (`models/mfa.go` requirement functions, `middleware/session.go` `setupRoute`; UI: `views/auth/SetupTwoStep.vue`).
   >
   > What it does:
   >   - The settings are `sign_in.require_two_step` (off, tenant admins, or everyone including the portal) at tenant scope or above, and `sign_in.require_two_step_system_admins` at system scope. They're in the tenant's "Call & voicemail defaults" section and the system settings.
   >   - A password sign-in to an account that must have 2FA and has none gets a session marked setup-only.
   >     - Its token says so. Requests reach only `/auth/me`, sign-out and the 2FA setup routes; everything else returns 403 with `code: two_step_setup_required`. WebSockets refuse it.
   >     - A setup-only portal sign-in gets no SIP credentials and provisions no registration.
   >   - The UI sends a setup-only sign-in to a standalone setup page. After the recovery codes are saved, the person signs in again with a code.
   >   - Renewing a setup-only session makes it a full one once 2FA is set up, or once it's no longer required.
   >   - A new install requires 2FA for system admins: it's set when the first admin is created. Upgrades leave it off.
   >   - The tenant checklist has a "Require two-step sign-in" item. It counts admins and other accounts that still have no factor (other accounts are users, and extensions with a web password).
   >
   > Not yet:
   >   - Unlike the design, the person signs in again after setup rather than carrying on in the same session. That also proves the code from their app works.
   >   - No system-level count of system admins without a factor; there's no system checklist to put it in.
   >   - SSO sessions and `amr` wait for S4.
   >   - A sole system admin who loses their phone and codes has no way back in except the database; break-glass is part of S5.
   >   - Not yet checked in the browser on the test stack.
4. **S4. OIDC sign-in:** identity providers, the code flow with PKCE, ID token checks, account matching and creation, and group-to-role mapping. Checked against the current Entra ID, Google and Okta documentation.
   > **Built 2026-12-25** (`models/identity_provider.go`, `utils/oidc`, `handlers/sso.go`; UI: `components/settings/SignInProviders.vue`, the buttons on `AdminLogin.vue`).
   >
   > What it does:
   >   - **Providers:** Tenant Settings → Single sign-on, and System Settings → Single sign-on for system admins. A provider has a type (Entra ID, Google Workspace, Okta, other), a button name, the issuer, client ID and secret (sealed, never sent back), allowed email domains, and on/off. Saving fetches the provider's configuration, so a wrong issuer is caught then. The page shows the redirect URI to register.
   >   - **The flow** is as designed: PKCE (S256), state and nonce kept 10 minutes as hashes in `SSOSignIn` (so it works across API instances), the code traded from the server, and a one-time code in the URL fragment that the page trades for the session within 2 minutes. Each state and code works once.
   >   - **The ID token:** RS256 or ES256 against the provider's keys, which are fetched again (no more than every 10 seconds) when a token names a key that's new; `iss`, `aud`, `azp`, `exp`, `iat` with a minute's leeway, `nonce` and `sub`. `email_verified: false` is refused. The token isn't stored.
   >   - **Accounts:** linked by provider and `sub` (`UserIdentity`), matched by email the first time. A tenant's provider reaches only that tenant's admins; the system's only system admins. A second person at the provider can't take an account that's already linked.
   >   - **Roles from groups** (tenant providers, off unless admin groups are set): a member of an admin group is a tenant admin, anyone else a user, updated at each sign-in. A role change ends the person's other sessions.
   >   - **Two-step:** a provider whose `amr` includes `mfa` or `otp` starts an `sso+mfa` session, which also meets the S3 requirement. Otherwise an account with CallSign two-step sign-in enters its code next (`sso+totp`, `sso+recovery`), and one that must set it up gets a setup-only session.
   >   - **Provider details:** Entra's shared issuers (with `{tenantid}`) are refused, so the issuer names one directory, and its `preferred_username` stands in for a missing email. Google accounts must have `hd` in the allowed domains, so a personal Google account using a work address can't sign in. The token request uses `client_secret_basic`, or `client_secret_post` when that's all the provider lists.
   >   - Every refusal is audited with the reason; successful sign-ins are audited as before, with the method.
   >
   > Different from the design:
   >   - **Admins only.** SSO is on the admin sign-in page and signs in system and tenant admins. A user account's token carries no extension, so a plain user would have nothing to open; the phone portal keeps its own sign-in. "Create on first sign-in" creates only people the admin groups make tenant admins.
   >   - The provider quirks are from what's known of Entra ID, Google and Okta, not checked against their documentation today.
   >
   > Not yet:
   >   - S5 (SSO only, break-glass admins, refusing password reset).
   >   - SSO for the phone portal, which would link a person to their extension.
   >   - Not checked against a real provider, or in the browser on the test stack.
5. **S5. SSO only:** the password sign-in setting, break-glass admins, and refusing password reset.
   > **Built 2026-12-25** (`handlers/sign_in_policy.go`, `models.PasswordRefused`; UI: the "Password sign-in" card under Tenant Settings → Single sign-on).
   >
   > What it does:
   >   - `Tenant.PasswordSignIn` is `allowed` or `sso_only`, with `User.BreakGlass` for emergency access admins. Both are set together at `PUT /tenant/sign-in-policy`. That endpoint refuses SSO only without a provider that's on and at least one emergency access admin whose account is on. Only the tenant's own admins can be chosen.
   >   - With SSO only, a password sign-in is refused (403, `code: sso_only`) for the tenant's users other than the emergency access admins. It's checked after the password, so a wrong guess can't learn who they are. Refusals are audited. System admins are unaffected.
   >   - Password reset makes no token for them; the answer is the same as for anyone, so it tells no one who signs in how.
   >   - Turning it on ends the password sessions that are no longer allowed, apart from the one making the change.
   >   - It applies only while one of the tenant's providers is on: turning the provider off, or deleting it, lets passwords work again, so a broken provider can't lock everyone out.
   >
   > Different from the design:
   >   - The mode is a field on the tenant rather than a setting, so it can only be changed through the endpoint that checks someone can still get in. (A system admin's tenant editor can still set it; it fails open without a provider.)
   >   - "At least one emergency access admin" is checked when the policy is saved. Turning that admin off or deleting them later isn't blocked; the others still sign in through the provider.
   >
   > Not yet:
   >   - The phone portal keeps its passwords; the design's option to turn those off too isn't built.
   >   - No SSO-only mode for system admins.
   >   - Not checked in the browser on the test stack.

Each step is tested in Go, against stand-ins where a provider is involved (an httptest OIDC provider with its own keys). Each is then checked in the browser on the test stack, once Docker works again.

## 8. Not in these steps

These need a decision:

- **Passkeys (WebAuthn).** These are the strongest second factor, but they need a library (`github.com/go-webauthn/webauthn`, BSD-3) and the browser API. `MFAFactor` leaves room for them.
- **SAML 2.0.** Some older providers only speak SAML. Validating signed XML by hand is a known source of serious bugs, so this needs a library (`github.com/crewjam/saml`, BSD-2). Entra ID, Google, Okta, JumpCloud and others all support OIDC, so SAML can wait until someone needs it.
- **SCIM provisioning.** This would let the provider create, change and remove users. It's a separate API with tokens per tenant.
- **Moving the token from `localStorage` to an HttpOnly cookie.** Short tokens with revocable sessions (S1) reduce the risk. Moving to cookies changes every API call and the WebSockets, and adds CSRF protection, so it would be a step of its own.

## 9. Open questions

- Should S3 also offer "everyone" for system admins' own tenant users, or is the tenant setting enough? (Proposed: the tenant setting is enough.)
- Is 15 minutes for the access token, and 12 hours idle and 7 days at most for the session, right for operator-panel users who keep a tab open all shift? (They refresh while the tab is open, so only the 7-day limit would sign them out.)
