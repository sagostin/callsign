# CallSign PBX — Setup, Usage & Feature Guide

## Table of Contents

1. [Initial Setup](#initial-setup)
2. [System Administration](#system-administration)
3. [Tenant Configuration](#tenant-configuration)
4. [Extensions & Users](#extensions--users)
5. [Call Routing](#call-routing)
6. [Feature Modules](#feature-modules)
7. [Device Management](#device-management)
8. [Communication Services](#communication-services)
9. [Monitoring & Reporting](#monitoring--reporting)

---

## Initial Setup

### Prerequisites

- **Docker** and **Docker Compose**
- **FreeSWITCH**: `configure.sh` can run it in Docker, built with the modules CallSign uses. Or install it on the host with at least `mod_xml_curl`, `mod_xml_cdr`, `mod_event_socket`, `mod_callcenter`, `mod_conference`, `mod_valet_parking`, `mod_local_stream`, `mod_spandsp` and `mod_flite`

### First Boot Process

1. **Set up and start**: run `./configure.sh`. It asks for the domain and the rest, writes `.env` with new secrets, and starts the services. To start them yourself later: `docker compose up -d`
2. The API container automatically:
   - Connects to PostgreSQL and runs all database migrations
   - Seeds a **default system admin** with the following fallback defaults (if environment variables are not set):
     - Username: `admin`
     - Email: `admin@localhost`
     - Password: `changeme123` (non-production only; **production requires `DEFAULT_ADMIN_PASSWORD` to be set**)
   - Override defaults via `DEFAULT_ADMIN_USERNAME`, `DEFAULT_ADMIN_PASSWORD`, `DEFAULT_ADMIN_EMAIL` environment variables
   - Seeds **3 default tenant profiles** (Starter, Professional, Enterprise)
   - Seeds the **usual outbound routes** for your country, `DEFAULT_COUNTRY` in `.env` (US if not set). They need a trunk before calls use them
   - Seeds the built-in **device templates**
   - Creates the **SIP profiles** `internal` and `external` and writes them to `/etc/freeswitch/sip_profiles/`. Files already there aren't read
   - Connects to FreeSWITCH via ESL (:8021) and starts all call handling modules

3. **FreeSWITCH configuration**, only for one you installed yourself: copy the files from `install/freeswitch/etc/freeswitch` and put your `FREESWITCH_API_KEY` in `xml_curl.conf.xml`. [FREESWITCH_INTEGRATION.md](FREESWITCH_INTEGRATION.md) explains how the two work together.

4. **Access the UI**: Navigate to the server's hostname. Log in at `/admin/login` with the default admin credentials. On a new install the first sign-in also sets up two-step sign-in.

### Domains, certificates and phone connections

`configure.sh` asks for the PBX's own domain, such as `pbx.example.com`. Each tenant has a domain of its own as well, which can be the customer's (`voice.acme.com`) or one under yours (`acme.pbx.example.com`). Point it at the server and set it as the tenant's SIP domain. Nothing else is needed: the web proxy (Caddy) gets a certificate for it the first time someone opens it, and renews it. It asks CallSign first, so only domains of tenants that are turned on get one.

A phone's tenant is the domain it signs in with, `1001@voice.acme.com`, whichever way it connects:

| Connection | Phone connects to | Certificate |
|---|---|---|
| Browser phone | `https://voice.acme.com`, through the website | The tenant's own |
| Desk phone, UDP or TCP (5060) | `voice.acme.com` | None |
| Desk phone, TLS (5061) | `pbx.example.com` | The PBX's |

FreeSWITCH can show only one certificate, so everyone on TLS shares the PBX's. CallSign copies it from the web proxy and loads each renewal without interrupting calls. Phones that get their settings from CallSign are set up for this when you choose **TLS** as the device's transport. On a phone you set up by hand, enter the tenant's domain as the server and the PBX's domain, port 5061, as the outbound proxy.

If your tenants are all under one domain of yours, a wildcard certificate (`*.pbx.example.com`, which should name `pbx.example.com` too) lets TLS phones connect by the tenant's domain. Put the certificate, its chain and its key, in that order, in both `/etc/freeswitch/tls/tls.pem` and `/etc/freeswitch/tls/wss.pem`, then run `fs_cli -x reloadcert`. CallSign leaves it alone until it ends; renewing it is up to you.

### Environment Variables

Key variables that must be set for production:

| Variable | Required | Description |
|---|---|---|
| `JWT_SECRET` | **Yes** | Secret for signing sign-in tokens, 32 characters or more |
| `ENCRYPTION_KEY` | **Yes** | AES key for data-at-rest encryption |
| `ENCRYPTION_SALT` | **Yes** | Salt for key derivation |
| `POSTGRES_PASSWORD` | **Yes** | Database password |
| `FREESWITCH_ESL_PASSWORD` | **Yes** | ESL authentication password (must match FreeSWITCH) |
| `FREESWITCH_API_KEY` | **Yes** | What FreeSWITCH signs in to the API with, 16 characters or more |
| `INTERNAL_API_KEY` | **Yes** | For services on the server, such as fail2ban; 16 characters or more |
| `DEFAULT_ADMIN_PASSWORD` | **Yes**, for the first start | The first system admin's password |
| `SMTP_HOST`, `SMTP_PORT`, `SMTP_USER`, `SMTP_PASSWORD`, `SMTP_FROM`, `SMTP_FROM_NAME` | No | The email server for the whole system. **System → Global Settings → Email server** can set one instead, without a restart, and takes precedence |
| `TRUSTED_PROXIES` | No | Reverse proxies whose `X-Forwarded-For` is believed (addresses or CIDRs), for the client's address in the audit log, sign-in and provisioning limits, and API keys. Empty trusts a proxy on the same server, as the bundled Caddy is. With another proxy or load balancer in front, list it too, with `127.0.0.1`, and set `trusted_proxies` in the Caddyfile. `none` trusts nobody |
| `SERVER_NAME` | No | What this server is called on **System → Servers**. Default: the machine's name. Servers that use one database, and a standby pair, need different names. With several servers, tenants are assigned to it: don't change it |
| `PEER_ADDRESS` | No | The other server of a standby pair; `./standby.sh` sets it ([STANDBY.md](guides/STANDBY.md)). `PEER_LISTEN` is where this one answers it (`:8090`) |
| `SERVER_ADDRESS` | No | Where the other servers reach this one, when several share the load ([SHARED_LOAD.md](guides/SHARED_LOAD.md)). Empty, it works alone. Not together with `PEER_ADDRESS` |
| `SERVER_SIP_ADDRESS` | No | Where the other servers send this one calls (`address` or `address:port`). Default: the address and port of FreeSWITCH's external SIP profile |
| `KEEP_COPIES` | No | Whether a server that shares the load keeps copies of another one's tenant files (`true`). They need as much disk space as the files. `COPIES_PATH` is where the lists of them are (`/var/lib/callsign/copies`) |
| `POSTGRES_HOST` | No | The database's address (`127.0.0.1`). Servers that share the load can have [a copy](guides/SHARED_LOAD.md#a-copy-of-the-database): both addresses, with a comma |
| `POSTGRES_SSLMODE` | No | `require` for a database on another machine that takes encrypted connections. Default: `disable` |

`.env.example` describes them all.

---

## System Administration

System administrators have global access. After first login, the recommended setup order is:

### 1. SIP Profiles

![SIP profiles](screenshots/system-sip-profiles.png)

SIP profiles define how FreeSWITCH listens for SIP traffic. Two are typically needed:

| Profile | Port | Purpose | Auth |
|---|---|---|---|
| **Internal** | 5060 | Extension registrations, WebRTC | Required (SIP digest) |
| **External** | 5080 | Trunk connections (inbound from carriers) | Not required |

Both are there from the first start. Change them at **System → SIP Profiles**, not in their files: codecs, NAT handling, TLS, RTP ranges and more. Changed settings apply after the profile is restarted, which ends its calls; the page says when.

### 2. SIP Trunks (Gateways)

![System trunks](screenshots/system-trunks.png)

Trunks connect CallSign to PSTN carriers. Add one under **System → Trunks → + Add Trunk**.

Each trunk has:
- **Connection**: Address, protocol (UDP/TCP/TLS), port, SIP profile
- **Signing in**: Username, password, realm, if the carrier wants them
- **Calls in**: The addresses the carrier calls from
- **Tenants**: every tenant, through carrier routes, or only one tenant, whose routing rules then send calls out on it
- **Caller ID**: whether the caller's number goes in the From header, for carriers that only read that. New trunks have it on unless they register. From-user and from-domain can be set through the API
- **SIP headers**: up to 10 names and values sent with every call out, for a carrier that asks for a token or an account number that way. Values are hidden once saved. Headers the system fills in itself, such as the caller's number, can't be set here. Tenants can set them on trunks of their own, at **Admin → Own Trunks**

A carrier may want a username and password for calls out without having you register. Then leave **Register with the carrier** off and choose **Use a username and password for calls out**.

How numbers are written for a carrier, and which trunk is tried first, is set on the routes (**System → System Routing → Outbound**).

A new trunk works as soon as it's saved. The list shows whether it's connected; **Restart** loads one again.

### 3. Numbers

**System → Numbers** lists every phone number on the server. A tenant sees its own under **Numbers**.

| | System admin | Tenant admin |
|---|---|---|
| Sees | Every number, with its tenant and trunk | The tenant's own numbers |
| Numbers on the system's trunks | Adds, gives out, moves, takes back and deletes them | Chooses where they ring |
| Numbers on the tenant's own trunks | Sees them, marked as the tenant's; can hand a number over to such a trunk, bring it back, move or delete it | Adds and removes them, and chooses where they ring |

- Write numbers with + and the country code, such as `+442079460958`.
- A number given to a tenant rings nowhere until its admin chooses where.
- Moving a number to another tenant clears where it rang. Its texts move with it.
- When a tenant takes a number to its own carrier, open the number and pick the tenant's trunk under **Arrives on**. It keeps ringing where it does. From then on the tenant's admins can remove it themselves; pick one of your trunks to bring it back.
- To let a tenant add and remove numbers on your trunks itself, open it under **Tenants → (tenant) → Call routing** and tick the box under **Numbers**.

### 4. Tenant Profiles

![Tenant profiles](screenshots/system-profiles.png)

Tenant profiles define resource limits and feature access. Three are seeded by default:

| Profile | Extensions | Devices | Queues | Ring groups | IVR menus | Conferences | Recording | Fax |
|---|---|---|---|---|---|---|---|---|
| **Starter** | 10 | 15 | 2 | 5 | 3 | 2 | ❌ | ❌ |
| **Professional** | 50 | 75 | 10 | 20 | 15 | 10 | ✅ | ✅ |
| **Enterprise** | Unlimited | Unlimited | Unlimited | Unlimited | Unlimited | Unlimited | ✅ | ✅ |

Custom profiles can be created. Limits are enforced at the API level — attempts to exceed a limit return an error.

A profile can also limit voicemail boxes, fax boxes, users, outside lines in use at once, texts, and storage for recordings. It turns modules on or off and sets defaults, which it can lock.

### 5. Access Control Lists (ACLs)

ACLs restrict SIP traffic by IP address. Managed at **System → Access Control**. Each ACL has nodes (CIDR rules) that allow or deny traffic. Used for:
- Restricting which IPs can register
- Carriers that call from addresses their trunk doesn't list (`providers`)
- Blocking known bad actors

### 6. Additional System Configuration

- **Texting connectors**: The providers that carry texts. System → Messaging → Connectors.
- **Texting numbers**: Which numbers send texts, on which connector. System → Messaging → Numbers.
- **AI providers**: Speech and language models for voices, transcripts and summaries. System → AI Providers.
- **Global Dial Plans**: Your own rules for every tenant's calls (before anything else, or after the tenant's own), and for calls in to numbers no tenant has. System → Global Dial Plans.
- **Audio**: Recordings, music on hold and prompts for every tenant. System → Audio.
- **Firmware**: Update desk phones. System → Firmware Updates.
  1. Add the maker's file (unzipped) with its version and every model it's for. No phone gets it yet.
  2. Open **Phones** and try it on one. The phone restarts to install it, and shows as up to date once it has fetched its settings again.
  3. **Use for all phones** sends it to every phone of those models the next time each fetches its settings; **Update phones now** tells the signed-in ones, a few seconds apart.

  It works with the built-in templates for Yealink, Grandstream, Cisco SPA504G and Snom D785 phones. Phones are given `PUBLIC_URL` as the server's address, so set it to one they can reach; without it they get the address they last used. Templates you edited or copied before this aren't changed: for those makes, start again from the current built-in template, or the phones may not get the firmware's address. Files are kept in `FIRMWARE_PATH` and aren't in the backups.
- **Device Templates**: System-level provisioning templates. System → Device Templates.
- **Config Inspector**: Browse FreeSWITCH configuration files. System → Config Inspector.
- **Security**: Addresses that keep trying wrong SIP passwords are blocked: the page shows which, what they tried, and lifts or adds a ban. A ban closes the SIP ports only, so whoever is banned by mistake can still open the website. Put your office's address in `SENTRY_WHITELIST` (`.env`) to never ban it. System → Security.
- **Backups**: Nightly system backups of the database and files, kept on the server. System → Backups. See [Backups and restore](#7-backups-and-restore).

### 7. Backups and restore

**Backups** (System → Backups) run nightly at 02:00 server time and keep the last 7, in `BACKUP_PATH` (default `/var/lib/callsign/backups`, in the API's storage volume). Each is one archive: the database, voicemail, faxes, call recordings (a switch on the page) and each tenant's audio. A backup on the server is lost with it, so set up off-site copies, or download backups from the page now and then.

**Off-site copies** (System → Backups → Off-site copies) upload each finished backup to S3-compatible storage (AWS S3, Backblaze B2, Wasabi, Cloudflare R2, MinIO…). Use a bucket, or a folder in one, for CallSign alone, with keys that can write, list and delete there; **Test** checks all three. Encrypt them:

1. Make a key pair where you'll keep it, not on the server: `age-keygen -o backup-key.txt` (the [age](https://age-encryption.org) tool). It prints the public key (`age1…`).
2. Paste the public key into "Encrypt to this age public key" and save. Each copy is then encrypted before it leaves the server.
3. Keep `backup-key.txt` safe and off the server, with your `.env` secrets: without it the copies can't be opened.

To restore from a copy, download it from the bucket (`aws s3 cp`, `mc cp`, or the provider's console), copy it and the key file onto the new server, and pass the key file to the restore command with `--identity` (below). `age -d -i backup-key.txt copy.tar.zst.age > copy.tar.zst` opens one without CallSign.

**Exporting one tenant** (System → Tenants → a tenant → Export) makes one file with its setup: extensions, numbers, routing, devices, audio and settings. It can also hold its history (calls, texts, faxes and voicemail, with their files) and call recordings. Use it to keep a copy before a big change, or to move a customer to another server. The file holds the tenant's passwords and keys, so it's encrypted with a passphrase you type. Keep the passphrase safe: it isn't stored, and the file can't be opened without it. Exports stay on the server for 3 days.

**Importing a tenant** (System → Tenants → Import Tenant) creates it from an export file: choose the file, type its passphrase, and **Upload and check**.
- **The check:**
  - It shows what will be created: extensions, numbers, phones and so on.
  - It lists anything already in use on this server: the domain, phone or texting numbers, user names, a phone's MAC address. Change or remove those here, then **Check again**.
  - It also lists anything it can't match. References to system-wide items (tenant profile, number groups, providers) are matched by name, so create those first if the tenant should keep them.
- **Import** then creates the tenant under new ids and copies its files.
- The phones register once their DNS or provisioning points at the new server.

**Backups don't contain `.env`.** Keep `ENCRYPTION_KEY`, `ENCRYPTION_SALT`, `JWT_SECRET` and the database password somewhere safe: a restore needs the same `ENCRYPTION_KEY` and `ENCRYPTION_SALT`, or stored secrets (connector keys, fax mailbox passwords, texting message text) can't be read.

**Restoring**, onto a fresh install:

1. Install CallSign as usual, with the old server's `ENCRYPTION_KEY` and `ENCRYPTION_SALT` in `.env`, and start it once so the database exists.
2. Copy the archive into the backup folder, then stop the API (leave Postgres and FreeSWITCH running):

   ```bash
   docker cp callsign-20261224-020000.tar.zst callsign-api:/var/lib/callsign/backups/
   docker compose stop api
   ```

3. Check the archive. This reads every file against its checksum, reads the database dump, and tries the key on the backup's secrets. Nothing changes:

   ```bash
   docker compose run --rm api ./callsign-api restore --dry-run /var/lib/callsign/backups/callsign-20261224-020000.tar.zst
   ```

   For an encrypted off-site copy, add the key file (copied into the container's backup folder too): `--identity /var/lib/callsign/backups/backup-key.txt`, then delete it from the server once restored.

4. Restore. It asks you to type `RESTORE` (or pass `--yes`). The database is replaced in one transaction, so on an error nothing changes; then the files are written back over the folders they came from:

   ```bash
   docker compose run --rm api ./callsign-api restore /var/lib/callsign/backups/callsign-20261224-020000.tar.zst
   ```

5. Start the API (`docker compose start api`). It rewrites FreeSWITCH's configuration from the restored database.

The restore refuses while anything else is connected to the database (stop the API first; `--force` overrides). It replaces every table the backup has; a table the backup doesn't know is left, which is why a fresh install is the clean target. Files already on the server that the backup doesn't have are left too. Backups listed on the page whose archive isn't on this server say so. `--files-only` writes the files back and leaves the database alone, for one of several servers that [share the load](guides/SHARED_LOAD.md).

---

## Tenant Configuration

### Creating a Tenant

![New tenant wizard](screenshots/system-tenant-wizard.png)

**System → Tenants → Create Tenant** sets up a tenant step by step, with its extensions, numbers and administrator, and creates nothing until the last step. The main fields:

| Field | Required | Description |
|---|---|---|
| **Name** | Yes | Organization/company name |
| **Domain** | Yes | SIP domain (e.g., `acme.callsign.io`) — must be unique |
| **Plan** | Recommended | The tenant profile, for its limits, features and defaults |
| **Active** | Yes | Turned off, nobody can sign in to its pages, calls to its numbers are refused, and its phones can only call each other and emergency numbers. For an hour after an emergency call, calls to its numbers get in, so emergency services can call back |

The tenant's dashboard then lists what is left to set up.

### Creating a Tenant Admin

Tenant admins are `User` records with role `tenant_admin` and a `tenant_id`. The wizard makes the first one; add more at **Settings → Admin Users** in the tenant. They log in at `/admin/login`.

### Tenant Settings

![Tenant settings](screenshots/tenant-settings.png)

At **Settings → Tenant Settings**:

- **General**: Name, time zone, country, fallback caller ID. Only a system admin can change the SIP domain. If the country isn't listed, a system admin adds it under **System → Global Settings → Countries**: how people dial there, an example number that checks it, and its emergency numbers. Built-in countries can be given more emergency numbers there too
- **Email server**: The tenant's own mail server for voicemail, fax and missed-call email, used while the system has none
- **Email templates**: The wording of emails
- **Modules**: Which features the tenant has
- **Call and voicemail defaults**: Recording, voicemail, parking and more, for everyone who has no setting of their own
- **Usage and limits**: What is used of the plan
- **Texting**: The tenant's texting settings
- **AI providers**, **AI summaries**: The tenant's own providers, and what summaries say
- **Single sign-on**, **API keys**, **Integrations**: Signing in with another system, and connecting others

Addresses for emergency calls are at **Settings → Locations**. For hotels, see [HOSPITALITY.md](guides/HOSPITALITY.md).

#### Sites

With more than one office, add each at **Settings → Sites**: its name, main number, address, time zone, hold music and language, and its people. Once there is a site, extensions have a **Site** field and the extension list can be filtered by it.

What a person gets, first match first:

| | Order |
|---|---|
| Caller ID | their own, their profile's, **their site's**, the tenant's fallback |
| Hold music and language | their own, their profile's, **their site's**, the tenant's |
| Address for emergency calls | their own location, **their site's**, their profile's, the tenant's default |
| Time zone | **their site's**, the tenant's |

The address comes before the profile's because people with one profile can be at several sites. Give someone who works from home a location of their own. The time zone counts for their call rules, statuses, wake-up calls and the times in their messages; schedules under **Inbound Calls** have their own, and desk phone clocks follow the phone's profile.

Deleting a site keeps its people. They go back to the tenant's settings and default location.

### Provisioning

![Provisioning](screenshots/tenant-provisioning.png)

Each tenant has a **provisioning secret** for secure phone auto-provisioning. Phones fetch their configuration via:
```
https://{server}/api/provision/{tenant_uuid}/{provisioning_secret}/{mac}.cfg
```

Provisioning templates define the XML/config format for different phone models (Yealink, Polycom, Grandstream, etc.).

---

## Extensions & Users

### Extension Model

![Extension detail](screenshots/tenant-extension-detail.png)

An extension represents a phone line (SIP endpoint). Each extension lives within a single tenant.

**Creating an Extension** (**Extensions**, then the button at the top):

| Field | Description | Default |
|---|---|---|
| **Extension** | Number (e.g., `1001`) | Required |
| **SIP Password** | Used by physical phones for SIP registration | Required |
| **Web Password** | Used for user portal / app login (bcrypt-hashed, separate from SIP) | Optional |
| **Effective Caller ID** | Internal display name/number | — |
| **Outbound Caller ID** | PSTN-facing display name/number | — |
| **Emergency Caller ID** | Used for 911 calls | — |

**Importing many at once** (**Extensions → Import**): choose a CSV file with up to 1,000 lines. You see what each line will do before anything is saved.

- The first line names the columns, in any order: Extension, Name (or First name and Last name), Email, Voicemail (yes or no), Voicemail PIN, Profile, Location, Site, Tags, Caller ID, MAC address, Phone model and Make. Only Extension is required. Commas, semicolons and tabs all work.
- A line with a MAC address also adds that phone, with the extension on its first line. For a second phone, add another line with the same extension.
- If any line has a problem, nothing is saved.
- Extensions that exist already stay as they are, so you can send the same file again after adding people to it. A phone that's new is added to them.
- SIP passwords are generated. Passwords in the file aren't used, and portal passwords are set on each extension.

**Call Settings**:

| Setting | Description | Default |
|---|---|---|
| Call Timeout | Seconds to ring before no-answer action | 30 |
| Toll Allow | Allowed call types: `domestic`, `local`, `emergency`, `international` | — |
| Ring Strategy | `simultaneous` (all devices at once) or `sequential` (ordered) | simultaneous |
| No-Answer Action | `voicemail`, `forward`, `hangup`, `queue` | voicemail |

**Limits** (on the extension, or on its profile for all its extensions; none unless set):

- **Calls at once.** At the limit the extension is busy to callers, wherever the call comes from, and what you set for a busy extension applies. It can't call out either, except to emergency numbers. Star codes keep working. A call to it counts from when it's answered. Allow 2 or more for transfers and call waiting. A limit also caps what someone can do with a leaked phone password.
- **Phones signed in.** How many phones can be signed in with the SIP password. Any more are refused until another signs out or its sign-in runs out. The portal and apps have sign-ins of their own and don't count. A phone that restarts takes its own place back, on its second try. A sign-in limit alone doesn't stop calls made with a leaked password: change the password.

After upgrading a server from before 2026-12-30, restart FreeSWITCH once. Until then only the last phone to sign in with an extension's password rings.

**Call Forwarding**:

| Type | When Triggered |
|---|---|
| Forward All | Unconditional — all calls immediately forwarded |
| Forward Busy | When extension is on another call |
| Forward No Answer | After ring timeout expires |
| Forward Unregistered | When no devices are registered |

**Other Features**:
- Do Not Disturb (DND) toggle
- Voicemail (enable/disable, PIN, email-to-voicemail, custom greeting)
- Follow-Me (ring external numbers after local devices)
- Call Recording (inbound and/or outbound)
- Hold Music (follows the tenant unless the extension picks its own)
- Call/Pickup Groups (answered elsewhere)
- E911 Location assignment
- Site, if the tenant has any

### Extension Profiles

Extension profiles are reusable templates that set defaults for extensions. They also support call handling rules that apply to all extensions using the profile.

### Call Handling Rules

Rules decide what happens to a call to an extension. Set them on the extension's **Call Handling** tab, on an extension profile, or let people set their own in the user portal.

**When** a rule applies: a call comes in, the extension is on another call, nobody answers, nothing is signed in, or do not disturb is on.

**Only if** (optional; all must be true):
- The caller's number or name, or whether the number is on a number list
- Whether the caller is in the shared contacts, or the extension's own
- Whether the extension, or a colleague, is free, on a call, not signed in or on do not disturb
- The number they called
- A time condition, a holiday list, or hours, days and dates

**Do**, step by step; the next step follows when nobody takes the call:
- Ring the phones and apps, or only some kinds of device
- Ring other numbers, together or one after another
- Send the call to an extension, ring group, queue, menu or outside number
- Voicemail, with the mailbox's usual greeting or another: a recording from **Audio → Recordings**, or one the user made in the portal
- Refuse or end the call

The first rule that is for the call and can act decides. **Try a call** under the list shows what a call would do, and why each rule above was passed over.

### Users vs. Extensions

- **Users** are web login accounts (username/email/password) with roles
- **Extensions** are phone lines (SIP credentials, call settings)
- A user can optionally be linked to an extension
- Extensions can also log in directly using extension-based auth (for the user portal)

### A forgotten admin password

**Forgot password?** on the admin sign-in page emails a link to choose a new one. The link works once, for an hour, and the person is then signed out everywhere. Two-step sign-in stays on. The page answers the same whether or not there's an account with that address.

It needs the system's own email server (**System → Global Settings → Email server**, or `SMTP_HOST`) and `PUBLIC_URL`. A tenant's own email server isn't used. Without them the page says so, and another admin can set the password: **Settings → Admin Users** in a tenant.

Admins who sign in only through single sign-on get no link. Neither do extensions: their portal password is set on the extension's page.

### The bell

The bell at the top of the admin pages lists what went wrong lately and may need someone. What comes in while a page is open also pops up, within about 20 seconds.

- **On a tenant's pages**, for 7 days: emergency calls (not address checks), voicemails nobody on call took, faxes that weren't sent after every try, and [call limits](#call-limits) that were reached. Also, for as long as they last, the [alerts](#alerts-by-email) about queues, the tenant's own trunks and wrong passwords. Admins who manage only some things see the alerts of those.
- **On the system's pages**: trouble with the servers or trunks and attacks for as long as they last, and backups that failed, or couldn't be copied off the server, and call limits of the system's that a tenant reached, in the last 7 days. The dashboard's System Alerts counts the same.

The number is how many you haven't seen; opening the bell marks them as seen, for you only. Ordinary calls, voicemails and texts aren't listed.

### Alerts by email

One email goes out when something goes wrong and one more when it's over, however long it lasts. The bell shows it in between.

| Alert | When | Over when | Goes to |
|-------|------|-----------|---------|
| Long wait in a queue | A caller waits longer than the time set for the queue | Nobody has for 2 minutes | The tenant's admins, and the addresses on the queue |
| Too few calls answered in time | Less than the share set for the queue, from the fifth call of the day. Once a day at most | The share is back for 5 minutes. A new day starts over without an email | The same |
| A trunk doesn't work | For 2 minutes it can't sign in, or the carrier doesn't answer the checks. Or the last 3 calls out failed, to more than one number | It has worked for 2 minutes. If only calls can tell, once one gets through | System admins, or the tenant's for its own trunk |
| Addresses banned for attacks | The first ban | A day without any | System admins |
| Wrong passwords for an extension | An address was banned for trying one of a tenant's extensions | A day without any | That tenant's admins and system admins |

- **Queues**: set the time to answer in and both alerts under **Queues → (queue) → Target and alerts**. They're off until you fill them in. The wallboard shows today's share whether or not there is an alert.
- **Trunks**: turn on **Check every 30 seconds that the carrier answers** on the trunk. New trunks have it on; those from before don't. Leave it off for a carrier that ignores such checks, since the trunk would count as down and get no calls.
- **Attacks**: a server on the internet is scanned all the time, so this alert may stay open for weeks. The bell shows how many addresses were banned in the last day; **System → Security** lists them.

Without an email server, or with no address on any admin, alerts only show in the bell.

### Admins who manage only some things

A tenant's admins have full access unless they are in a permission group. To let a receptionist change the hours but not the trunks:

1. **Settings → Permission Groups → New Group.** Start from one of the examples, such as Front desk, then choose **No access**, **View** or **Manage** for each area.
2. **Settings → Admin Users**, open the person, or add them, and choose the group under **Access**.

They see only the pages of those areas, and on a page they may only view, a note says so. A change to a group counts from the next click; nobody has to sign in again. Admin users, permission groups, sign-in settings, API keys, integrations, the email server, email wording and the audit log always need full access.

- You can't change your own access, so someone with full access always remains.
- When only single sign-on is allowed, at least one emergency access admin needs full access.
- A sign-in provider that creates admins can put them in a group: **Tenant Settings → Single sign-on**.

---

## Call Routing

### Calls In

![Phone numbers and routing](screenshots/tenant-routing.png)

**Admin → Numbers** lists the tenant's phone numbers. Open one to choose where it rings:

- **Calls to this number**: an extension, ring group, queue, IVR menu, voicemail, time condition, call flow, outside number and so on.
- **Queue priority** and **Skill they need**: where its callers stand in a queue (see [Queues](#queues-call-center)).
- **Caller rules**: send some callers elsewhere, by their number.
- **Returning callers**: first ring whoever last called this person or spoke to them, if that was within the time you pick. When they aren't free or don't answer, the call goes on as usual. You can limit it to a time condition. Call blocks and caller rules come first, and callers who hide their number are treated like everyone else. The call's history shows who was tried, or why they weren't.
- **Missed calls**: text callers nobody answers. Shown once the tenant has a texting number.
  - It comes from this number, or another texting number. In the US and Canada that number must be registered for texting, or carriers block it.
  - Write your own message or leave it empty for the one shown. Pick **Open hours** to send other words when you're closed.
  - A caller gets it once a day at most. Voicemail, menus and a queue nobody answered count as missed. Hanging up within 4 seconds doesn't.
  - It isn't sent to hidden, toll-free or foreign numbers, to anyone who texted STOP, or to callers waiting for a queue to ring them back.
  - The conversation waits under **Resolved** in Messaging and opens when they answer. The call's history shows whether the text went.
- **Fax detection**: send faxes to a fax box.

**See its call flow** draws the whole way a call to it takes.

Calls to numbers that no tenant has can be handled at **System → System Routing → Global Inbound**.

### Calls Out

**Routes** say which trunk takes which numbers. A system admin sets them at **System → System Routing → Outbound**:

| Field | Description |
|---|---|
| Match | The full number, or the digits as dialed |
| Prefix and length, or pattern | Which numbers it is for |
| Remove first digits, Add in front | How the carrier wants the number |
| Trunk, and another if it fails | Where the call goes |
| Call class | What an extension must be allowed to call |
| Order | Lower is tried first |
| Used by | Every tenant, or only those it's allowed to |

The usual routes for your country are there from the first start; **Add usual routes** adds another country's. For North America:
1. **Emergency** (911)
2. **Local/Toll-Free**: 7 to 11 digits, as dialed
3. **Long Distance**: sent as 11 digits
4. **International**: sent with 011

Trunks for emergency calls can be set apart, on the **Emergency** tab.

**Routing rules** are the tenant's own, at **Admin → Routing Rules**, and come before the system's routes. A rule can go by the number, the extension's tags or a schedule, and send the call to a trunk or another place, or refuse it. See [ROUTING_RULES_DESIGN.md](ROUTING_RULES_DESIGN.md).

### Call Blocks

![Call block](screenshots/tenant-call-block.png)

Refuse calls from numbers you don't want, and stop calls to numbers nobody should dial. Managed at **Admin → Call Block**.

- **Match**: one number, every number starting a certain way (`+1900`), callers without a number, or a regular expression.
- **Stop calls**: from the number, to it, or both. Rules for outgoing calls also apply to forwards and faxes. They never stop calls to extensions or emergency numbers.
- **The caller gets**: call declined, or busy.
- **Import** takes a list, one number per line. End a line with `*` to block every number that starts that way.

Each rule shows how many calls it has stopped, and a blocked call's journey names the rule.

**For every tenant**: system admins keep a list at **System → Block List**. It works the same way, with numbers written with + and the country code, and applies to all tenants from the next call. Tenants can't turn it off. They see that the provider's list stopped a call, but not its notes. For an hour after someone in a tenant calls an emergency number, neither list stops calls coming in to that tenant.

### Call Limits

A phone password that gets out can cost thousands in a night. Call limits catch that: when an extension or the whole company makes more outside calls than usual, admins get an email and an alert in the bell, and if you choose, more of those calls are refused.

Set them at **Admin → Call Limits**:

- **Counts**: all outside calls, international calls, or a class of call such as premium-rate. From the United States and Canada, international includes the other countries dialled with +1, such as Jamaica, and 900 numbers.
- **For**: each extension, or the whole company.
- **Limit**: calls, minutes or both, in the last hour or the last 24 hours. Calls that weren't answered count as calls.
- **At the limit**: email only, or email and refuse. Refused calls work again as earlier ones pass out of that time, or at once with **Allow again** under what was reached. Calls already going on aren't cut off.
- **Calls abroad**: every country, or only those you list.

Limits apply to phones, apps, forwards, faxes and the API. Broadcasts, queue callbacks and calls to people on duty count for the company, not for an extension. Emergency and toll-free calls are never counted or refused.

**For every tenant**: system admins set limits at **System → Call Limits**, for all tenants, a plan or one tenant. The closest one counts, so a tenant that calls abroad a lot can have a higher limit, or none (leave calls and minutes empty). A new system starts with two that only send email: 20 international calls or 120 minutes an hour for each extension, and 200 calls or 1,000 minutes a day for each tenant. Tenants see these limits and can add their own, but only a system admin can lift what the system's limit stopped.

Emails about limits go to the tenant's admins. System admins get one too when a limit of theirs is reached. Integrations can subscribe to `call.limit_reached`.

### Account Codes

Ask callers for a code before certain outside calls, to limit who makes them or to bill them to a client or project.

1. Add codes at **Admin → Account Codes**, one at a time or with **Import** (`name, code, account code, tags`, one per line). A code can't be shown again after it's saved.
2. Edit a rule at **Admin → Routing Rules**. With tags on the rule, set **Everyone else** to *Enters an account code*: extensions with a tag aren't asked, and only codes with one of the tags work. Without tags, set **Account code** to *Everyone enters one first*.
3. Check it with **Try a number** on the same page.

The caller hears a prompt, enters the code and presses `#`. They have three tries. Ten wrong codes in 15 minutes lock the extension out for the rest of that time. The account code goes on the call record; without one, the code's name does.

**Number lists:** a rule can go by a list of numbers, such as those local to an office. Under **Admin → Number Lists**, upload a list or give the address CallSign should fetch it from (every 15 minutes to every week). Then pick it in a rule: only numbers on it, or only those not on it. To send local calls straight out and ask for a file number on the rest, put a rule for the list first, and below it one for any number that asks for a code. A list can also name the trunks for each number. Providers keep their own under **System → System Routing → Number Lists** and allow them to a tenant under **Tenants → (tenant) → Call routing**. If a list can't be fetched, can't be read, is empty or has lost more than half its numbers, the numbers from before stay in use and the page says why. The format is in [Routing rules](ROUTING_RULES_DESIGN.md#number-lists).

**Own trunks:** a tenant can connect its own carrier. First set how many it may have under **Tenants → (tenant) → Call routing → Trunks of its own**. Its admins then add the carrier under **Outbound Calls → Own Trunks** and pick it in a routing rule. Calls that come in on it reach only the numbers you've given that tenant, and emergency calls stay on your routes. Its addresses are let in automatically.

**Calls in from your trunks:** the switch refuses calls from addresses it doesn't know. The address of each of your trunks is let in automatically and looked up again every minute (**System → Trunks → (trunk) → Calls In**). If the carrier calls from other addresses too, list them there. For a trunk that only takes calls out, turn it off. Entries you make on the `providers` list under **Access Control** still count, and an address denied there stays out.

**Any code, for the call record:** to have callers enter a file or client number that CallSign doesn't know, set **Which code** on the rule to *Any number, for the call record*. You can limit how many digits it has. Whatever they enter goes on the call record; entering nothing refuses the call.

**Codes from your own system:** billing or practice software can decide on codes that aren't on the list. Add a connector at **Tenant Settings → Integrations**, then pick it under **Codes from your own system** on the Account Codes page and check it with **Try a code**. If it doesn't answer in time, the call is refused; codes on the list go on working. [ROUTING_RULES_DESIGN.md](ROUTING_RULES_DESIGN.md) has the request and the answer.

System admins can set the same on a carrier route (**System → System Routing → Outbound**). Each tenant then needs its own codes to use that route.

Emergency calls never ask for a code. Faxes, broadcasts, callbacks and forwards can't enter one, so they are refused unless the extension has the rule's tag. While the far end rings, the caller hears a plain ringing tone instead of the carrier's.

---

## Feature Modules

### IVR / Auto-Attendant

![IVR editor](screenshots/tenant-ivr-form.png)

Menus callers use by pressing keys. Managed at **Admin → IVR Menus**.

Features:
- Drawn as a flow: steps on a canvas, joined by lines
- Prompts from a recording, a phrase, or text read by a voice
- Each key goes straight to a destination or on to another step; menus can lead to menus
- Callers can dial an extension directly, if the menu allows it
- Steps for no input and wrong input, with a number of tries
- Steps that branch by time or by a value, ask another system, or send a text

**The voice that reads text.** Set it once under **Tenant Settings → Call and voicemail defaults → Voice for spoken text**, and press **Listen** to hear it. Menus, phone codes, reminder calls and broadcasts all use it. A menu step can pick another voice. A system admin can set it for a plan or for everyone.

- Built-in voices are always there. For natural ones, a system admin adds a provider under **System → AI Providers** and ticks **Also reads text aloud**.
- A provider's voice is asked for each text once. The audio is made when you save a menu, so callers don't wait for it. Text that's filled in during a call, such as the caller's name, is made on that call and may take a moment.
- If the provider is slow or down, callers hear the built-in voice.

**Phrases** (**Audio → Phrases**) are one message made of several pieces, in order: recordings, text read by a voice, values from the call, and pauses. For example, "You are caller", the place in line, "in line". Choose a phrase wherever you'd choose a recording in a menu, a broadcast or a scheduled call, and press **Listen** to hear it with sample values.

- **Values** are read by the language's recorded sounds: digit by digit, as a number, as money, as letters, or as a date or time in the tenant's time zone. Dates are written `2026-03-01` or `2026-03-01 15:30`.
- **In a menu**, a value can be anything the menu knows: what the caller entered, or a name set by a web request or a Set Variable step, such as `${balance}`.
- **When joining a queue**, a phrase can say the caller's place in line and the estimated wait. Choose it in the queue's **Message when a caller joins**.
- A value a call doesn't have is left out, and the rest plays.
- A system admin's phrases, under **System → Audio**, can be used by every tenant and are read in each tenant's own voice.

### Queues (Call Center)

![Queues](screenshots/tenant-queues.png)

ACD (Automatic Call Distribution) queues route calls to agents. Managed at **Admin → Queues**.

**Queue Settings**:
- **Strategy**: Ring All, Longest Idle Agent, Round Robin, Top Down, Least Talk Time, Fewest Calls, Sequential by Agent Order, Ring Progressively, Random
- **Timeouts**: Max wait time, max wait with no agents
- **Agent Settings**: Wrap-up time, reject/busy/no-answer delays
- **Announcements**: Position in queue, estimated wait time, periodic announcements
- **Callbacks**: Callers can request a callback instead of waiting
- **Returning callers**: first ring the agent who last called or spoke to an outside caller, if that agent is ready for a call. When they don't answer, the caller waits for anyone and keeps their place. That ring time counts as waiting
- **Survey**: ask callers up to three questions once the agent hangs up (see below)
- **Exit Action**: Where callers go when nobody takes the call in time

**Urgent callers.** Set **Queue priority** to High or Urgent on a number, on one of its caller rules, or on a menu key or step. In any queue the call reaches, urgent callers are answered first, then high, then everyone else, each by how long they've waited. The last one set counts: a caller rule over the number, a menu key over both. Callbacks keep it too.

**Skills.** List what some agents can do, such as a language, under **Admin → Queues → Skills**, and pick who can. Then choose the **Skill they need** on a number, caller rule, or menu key or step. Each queue rings its agents with that skill first. After the queue's **Wait for an agent with the skill** (60 seconds unless you change it), its other agents are rung too, and the caller keeps their place. If nobody with the skill is signed in, the others are rung at once. Set the wait to 0 to ring only people with the skill, however long it takes. A queue where no agent has the skill treats the caller like any other.

**Surveys.** Turn one on in the queue's **Survey** section. Each question is read by the tenant's voice or played from a recording, and the caller presses a key from 1 to 5.

- It starts when the agent hangs up first. Callers who hang up, or were put through to someone else, aren't asked.
- Nobody is asked again within the days you set, by any of the tenant's queues. Callers who hide their number are never asked.
- A question with no answer is asked twice, then the call ends.
- The recording stops before the first question.
- Answers show on the call in **Call History** and its export. **Reports → Queues** has the average of each question, queue and agent.

**Agent Management**:
- Agents are extensions assigned to a queue with a tier level and position
- States: Logged Out, Available, Available (On Demand), On Break
- Agents log in and out with `*90` and `*91`, or `*22` for either
- Admins can pause an agent
- **Admin → Wallboard** shows who is waiting, what each agent is doing, and the share of today's calls answered within the queue's time

### Conferences

![Conferences](screenshots/tenant-conferences.png)

Conference bridges for multi-party calling. Managed at **Admin → Conferences**.

Features:
- Dial-in access via extension number
- Participant and moderator PINs
- Wait for moderator option
- Participant limit: once a room is full, further callers hear that it is full. Someone with the moderator PIN can still join
- Mute on join
- Recording (per-session)
- Live control (mute/unmute/deaf/kick/lock individual or all participants)
- Session history with participant tracking
- Conference statistics (total sessions, participants, peak concurrent, durations)

Users can make their own rooms in the portal (**Conferences → New Room**): a name, the number to dial, an optional PIN, a size limit, and whether people join muted. They can change or delete only rooms they made, and they see the PINs only of their own rooms. A room's **Share** lists the tenant's phone numbers that ring it; point a number at a room under **Numbers** to give it one.

**Music on hold.** Upload music at **Admin → Audio → Music on hold**. Each playlist you make is a separate choice (for example "Holiday"). Once a tenant has music, its extensions, queues and conferences hold to it unless one is set to something else, and the queue form lists every choice. Changes take effect without restarting anything.

**Automatic recording.** Set which calls are recorded once, under **Tenant Settings → Call and voicemail defaults**: calls received, calls made, or all. A plan or the whole system can set it too, and lock it. An extension can choose differently on its **Call Handling** tab, or with `*82` and `*83`, and an extension profile can say always or never for everyone on it. Ring group and queue calls follow the tenant's choice; a queue call is recorded from when an agent answers. Many places require telling callers they're recorded.

**Recording retention.** Call recordings are kept for 90 days unless the tenant, its plan or the system says otherwise (same page), then deleted along with their transcripts and summaries. A change applies to calls recorded from then on. The check runs hourly.

### Ring Groups

![Ring groups](screenshots/tenant-ring-groups.png)

Ring groups ring multiple extensions for incoming calls. Managed at **Admin → Ring Groups**.

- **Ring strategy**: Ring All, Sequential, Enterprise, Rollover, Round Robin, Random
- **Members**: Extensions and outside numbers, with individual timeouts
- **Timeout action**: What to do if no one answers

### Feature Codes (Star Codes)

![Feature codes](screenshots/tenant-feature-codes.png)

Feature codes are dialed star codes that trigger PBX actions. Managed at **Admin → Feature Codes**.

Each tenant has its own set, added in groups and changed freely. Codes start with `*` or `#` and can use regex for variable capture (e.g., `*57(\d{2})` for parking to a specific slot).

**Usual codes** (a tenant can change them):

| Code | Action | Description |
|---|---|---|
| `*97` | Check Own Voicemail | Your own mailbox |
| `*98` | Check Any Voicemail | Asks which mailbox |
| `*99101` | Leave Voicemail | A message for 101, without ringing it |
| `*72` / `*73` | Call Forward | Forward all calls / stop |
| `*78` / `*79` | Do Not Disturb | On / off |
| `*21` | Follow Me | On or off |
| `*67` + number | Hide Caller ID | For this call |
| `*69` | Call Return | Call back the last caller |
| `*8` | Group Pickup | Answer a call ringing in your pickup group |
| `**101` | Directed Pickup | Answer a call ringing at 101 |
| `*80101` | Intercom | Call 101, which answers on speaker |
| `*81` | Page Group | Speak to a group of phones |
| `*56` | Park | Park in the next free slot: hold the call, dial `*56`, hear the slot number, complete the transfer. **Tenant Settings → Call and voicemail defaults** can send a call nobody picks up back to whoever parked it |
| `*5701` / `*5801` | Park Slot | Park in slot 01 / pick it up |
| `*1` / `*2` | Transfer | Blind / attended |
| `*3` | Record This Call | Pressed during a call: starts recording it, and again to stop |
| `*82` / `*83` | Automatic Recording | Turn automatic recording of your calls on / off |
| `*01` | Speed Dial | Slot 1 of a list |
| `*85` | Conference | Start a conference |
| `*28` | Call Flow | Switch a call flow |
| `*90` / `*91`, `*22` | Queue Agents | Log in / out, or whichever applies |
| `*50101` / `*51` | Hot Desk | Use this phone as 101 / stop |
| `*33101`, `*34101`, `*35101` | Monitoring | Listen to, whisper on or join 101's call; needs **Monitor calls** |
| `*411` | Dial by Name | Find someone by name |
| `*925` | Wake-up Call | Ask for one |
| `*43`, `*44`, `*45` | Tests | Echo, hold music, tone |

Codes of your own can do any of these, send a request to a connector (**Tenant Settings → Integrations**), or run chosen FreeSWITCH applications.

### Call Flows

Call flows are multi-state routing switches (e.g., Day/Night mode). Managed at **Admin → Call Flows**.

- Define 2+ states, each with a destination (IVR, queue, extension, voicemail, etc.)
- Switch between states by dialing a code, through the API, or on the page under **Switches**, which also shows the state each flow is in
- Use in routing: inbound routes can target a call flow

### Time Conditions

![Time conditions](screenshots/tenant-time-conditions.png)

Time-based routing that changes destinations based on schedule. Managed at **Admin → Time Conditions**.

- **Schedule**: Days of week, start/end time, timezone
- **Match destination**: Where to route during scheduled hours
- **No-match destination**: Where to route outside hours
- **Holiday override**: Link to a holiday list for special routing on holidays

### Holiday Lists

Named lists of dates for holiday-specific routing. Managed at **Admin → Time Conditions → Holiday Lists**.
A list can follow a calendar on the web (iCal). Linked to time conditions for automatic holiday overrides.

### Speed Dials

Lists of short codes for phone numbers and extensions, at **Admin → Speed Dials**. Each list has a prefix and each number a slot: with the prefix `*0`, slot 1 is dialed as `*01`.

### Paging

![Paging groups](screenshots/tenant-paging.png)

Speak to several phones at once: they answer by themselves, on speaker. Managed at **Admin → Paging**. Pick the extensions, or give a range such as 1100 to 1199, which also covers extensions added later.

### Call Broadcasts

Calls a list of people and plays them a message. Off until you turn on **Call broadcast** under **Tenant Settings → Modules**; then it's at **Admin → Call Broadcast**.

1. Create a broadcast: the message (text or a recording), the list of numbers or extensions, which of your numbers the calls come from, and the calling hours.
2. Saving calls nobody. Open it and choose **Start now**, or a time under **Or start later**.
3. Follow each call on the same page. **Pause** lets calls under way finish; **Resume** carries on with whoever is left.

People who press 9 after the message go on the **Do not call** list, and broadcasts skip them from then on. Check the rules for automated calls where you and the people you call are: consent and calling hours are your responsibility.

### Call Recording

Recordings are at **Admin → Call Recordings**.

Features:
- Record inbound, outbound, or both
- Playback and download
- Recording notes
- Transcripts and summaries, with a provider under **System → AI Providers** or the tenant's own
- `*3` during a call, or Record in the softphone, records that call only. The other person hears that recording started and stopped, unless **Tell the other person** is off in Tenant Settings

---

## Device Management

### Devices

Physical phones, softphones, and generic devices. Managed at **Admin → Devices**.

- Assign device to an extension (device registers as the extension)
- Support for multiple devices per extension (simultaneous ringing)
- Line configuration (which extensions appear on which buttons)
- Remote call control via API: hangup, transfer, hold, dial

### Gateways with many ports

A gateway lets ordinary analog phones use the PBX, such as the phones in hotel rooms. Each of its ports is one extension.

1. Make the extensions, say 101 to 148.
2. Make a **device profile** for your gateways, and under **Extra settings**, **For each port or line**, say how a port signs in, with the names the maker uses (see below).
3. Add the device: its MAC address, its model, the profile, and 48 under **Ports**. Grandstream has a blank **Gateway** model for this, which holds only what you add. For other makers, make a template first.
4. Under **Ports**, put extensions 101 to 148 from port 1 and press **Fill ports**, or type an extension on a port.
5. Press **Preview the settings file** to see what the gateway will be given, then save.

A port keeps its number whatever changes on the others. One with no extension is sent empty, so a gateway forgets who was there. Once the gateway has fetched its settings, the table shows which ports are signed in. An extension's own page, on **Devices & apps**, shows its port, and can move it to another.

A gateway has no keys and no hot desking. It can have up to 500 ports.

### Extra settings

Add settings a template doesn't have, or change the ones it does, without editing the template. Write one on each line, with the maker's own names:

```
# on every port
P{{add 1000 .Port}} = {{.UserID}}
P{{add 2000 .Port}} = {{.Password}}
```

These numbers are only an example. Take the real ones from the maker's list of settings or from a file exported by the gateway.

| You write | It becomes |
|---|---|
| `{{.Port}}`, `{{.Index}}` | The port or line, counted from 1 or from 0. `{{add 1000 .Port}}` adds to it |
| `{{.UserID}}`, `{{.AuthUser}}`, `{{.Password}}` | How the extension there signs in |
| `{{.Extension}}`, `{{.DisplayName}}`, `{{.Label}}` | Its number, its name, and the label of the port or line |
| `{{if .Used}}…{{end}}` | Only on a port with an extension |
| `{{.Server}}`, `{{.ServerPort}}`, `{{.Transport}}`, `{{.Domain}}`, `{{.OutboundProxy}}` | Where the device connects |
| `{{.MAC}}`, `{{.Model}}`, `{{.DeviceName}}`, `{{.Ports}}` | The device |

They can be set in four places. When two set the same name, the one further down wins:

1. The device profile, for the whole device and for each port or line.
2. The device, for the whole device and for each port or line.
3. The extension, for a type of device: any, one maker, or one model. These follow it to whichever device it's put on.
4. The extension's own port or line on that device. Edit it on the device, or on the extension's **Devices & apps** tab.

The preview lists every extra setting with where it came from. A name that can't be right, or a field that doesn't exist, is refused when you save.

Settings inside groups of other settings, as in Fanvil's files, can't be reached this way: edit the template for those.

### Device Profiles

A profile groups phones (**Devices → Device Profiles**). It gives them a provisioning template, unless a phone has one of its own. It also sets their time zone, language, date and time, call waiting, ringer volume, codecs, silence detection, echo cancellation, encryption and T.38. A phone picks up a change the next time it fetches its settings, usually at a restart.

**Shared keys.** Under **Keys**, add the busy lamps and speed dials every phone in the profile should have. They come after the phone's own lines and keys, in the order shown, so nothing already on a phone moves; one the phone has itself isn't added twice. The device's page lists what it gets from its profile. A key can watch an extension, a parking slot, a call flow, do not disturb or call forwarding. For the last two, leave the extension empty for each phone's own. Pressing one uses it: call the extension, park or pick up, switch the call flow, or turn your own do not disturb or forwarding on and off.

Phones differ in what they can be told, so the page says under each setting which phones aren't given it:

| | Time zone | Language | Date | Time | Call waiting | Ringer volume | Codecs | Silence detection | Echo cancellation | Encryption |
|---|---|---|---|---|---|---|---|---|---|---|
| Yealink | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ |
| Poly | ✔ | | ✔ | ✔ | ✔ | | ✔ | ✔ | ✔ | ✔ |
| Grandstream GXP | ✔ | ✔ | ✔ | ✔ | ✔ | | ✔ | ✔ | | ✔ |
| Grandstream HT802 | ✔ | | | | ✔ | | ✔ | ✔ | ✔ | ✔ |
| Cisco | ✔ | | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ | | |
| Snom | some | ✔ | ✔ | ✔ | ✔ | ✔ | ✔ | | | ✔ |
| Fanvil | ✔ | | | ✔ | ✔ | | ✔ | ✔ | | |

T.38 is for the HT802. Encryption is offered, not required, so a call with something that can't encrypt still works. Summer time follows the place's own rules; a place with none, or with unusual ones, gets its offset of the day the phone asks. Snom phones know only the countries built into them.

A template you write or edit takes a setting when it reads the maker's name for it (`yealink_time_zone`, say); the names are in `api/models/device_profile_settings.go`. A template with a fixed value keeps it. **Config overrides** in a profile win over all of these.

Saving a device or a profile through the API changes only the fields you send.

### Device Templates

![Device templates](screenshots/tenant-device-templates.png)

Model-specific provisioning templates (Yealink T54W, Polycom VVX, etc.). System-level templates can be copied to tenant level for customization.

### Auto-Provisioning

Devices can auto-provision using the provisioning URL. The system generates device-specific configuration files based on templates, substituting variables for:
- SIP credentials (from extension)
- Server address
- Line assignments
- Firmware URL
- Tenant branding
- Feature keys / BLF subscriptions

### The Portal as an App

People can install the portal from **Settings → App & Notifications**, and turn on notifications for incoming and missed calls there or on the dialer. Both need the site on HTTPS.

**Calls while the app is closed.** With notifications on, a call also shows on a device whose app is closed. **Answer** opens the app and connects the call, which takes a few seconds; **Decline** needs no app. People can turn it off for a device on the same page.

- The server has to reach the browser makers' push services over HTTPS, and `PUBLIC_URL` should be the site's https address. There's no account to set up.
- On an iPhone or iPad the portal has to be on the Home Screen (iOS 16.4 or later).
- These sign-ins don't end when unused, only after the most days a sign-in lasts (7 unless changed), or a closed app would stop ringing overnight. The device then says to sign in again. It applies to extensions, never to administrators: to have the usual limit, turn it off in the system settings, under sign-in.
- An extension with such a device rings for its full ring time, even if no phone is signed in.
- After changing `ENCRYPTION_KEY`, each device has to open the app once.

- Calls ring on every page of the portal, and while its window is behind others or minimised. It has to be open: closed, or on a phone soon after the screen locks, it doesn't ring. Set call handling to ring another number as well.
- With the portal open in several windows, one has the phone. **Use it here** on the dialer moves it.
- iPhone and iPad: Share, then Add to Home Screen. Safari on a Mac: File, then Add to Dock.

### What's Signed In

**Admin → Signed In** lists the phones and apps that are signed in now: the extension, which phone or app it is, its software, address and connection, and when it renews. A phone that isn't on the list can't ring. Browser phones come through the website, so theirs can be the address of the server or its proxy.

**Sign out** ends one of them. A call it's on goes on. What's still on, with the right password, signs in again by itself within a few minutes. To stop that, choose **Sign out and keep it out**:

- For a softphone or app, it also ends the person's portal sign-ins everywhere, so they need their password again. If someone else knows that password, change it too.
- For a phone set up by hand, it also changes the extension's phone password. Desk phones that get their settings from here fetch the new one; for others, generate a password on the extension's page (**Regenerate**) and type it into the phone.
- A desk phone that gets its settings from here would fetch the new password, so it isn't offered there. Remove its line, or the device.

### Client Registrations

WebRTC and softphone clients register through client registration records. These track:
- MAC/device identifier
- Extension assignment
- Registration status
- Last registration time

---

## Communication Services

### Voicemail

![Voicemail manager](screenshots/tenant-voicemail.png)

Per-extension voicemail boxes. Managed at **Admin → Voicemail**.

- Custom greeting files
- PIN protection
- Email notifications (voicemail-to-email with audio attachment)
- MWI (Message Waiting Indicator) updates to registered phones
- Web playback in admin and user portals
- Check via feature code (*98) or user portal

### SMS/MMS Messaging

Two-way texting (SMS/MMS). The inbox is at **Admin → Messaging**, and the numbers and who uses each at **Admin → Messaging Numbers**.

- Conversation-based UI (threaded by contact)
- Goes through the connector set up under **System → Messaging** ([kinds of connector](MESSAGING_CONNECTORS_DESIGN.md))
- Media transcoding for MMS (FFmpeg-based size optimization)
- Message queue with retry logic
- Real-time delivery via WebSocket
- Shared numbers that several people answer, and personal ones
- People who text STOP aren't texted again
- **Ready-made replies**: write them at **Admin → Ready-made Replies**. In a conversation, the button next to the paper clip puts one in the message, to change before sending. `{person}` becomes their first name, if they're in your contacts
- Numbers can text callers nobody answers: see **Missed calls** on the number

### Fax

![Fax server](screenshots/tenant-fax.png)

Send and receive faxes, over T.38 or audio. Managed at **Admin → Fax Server**.

- **Fax Boxes**: receive and keep faxes, and send from the box's number. The person on the box's extension sees its faxes in their portal. A box can email received faxes to a list of addresses, and has its own number of days to keep them
- **Delivery**: pass received faxes on to other systems, in an order you choose
- **Send Fax**: Upload document, enter destination, send
- **Job Tracking**: View pending, completed, and failed fax jobs with retry
- **Download**: Download received/sent fax documents

### Contacts

**Communications → Contacts** is one phonebook for the company. Everyone sees it in their portal, and only admins change it. A caller in it shows by name on ringing phones, in the softphone and in call history, whatever name the carrier sends. An extension's own contact for the same number comes first in its portal. When several contacts share a number, calls show their company, if they have the same one.

**Import** reads a CSV file with up to 5,000 lines and shows what each line will do before anything is saved. Files exported from Google Contacts and Outlook work as they are.

- A line with a number you have already updates that contact. Empty cells change nothing, so the same file twice changes nothing.
- A line with no name or company, or nothing to reach them by, is left out. The rest is imported.
- **Export** gives a file you can edit and import again.

**Show on desk phones** is off until you turn it on, because anyone who can use one of the phones can then read the contacts. Phones load them when they next fetch their settings, so restart a phone to have them now.

| Phones | Contacts they get |
|--------|-------------------|
| Yealink | 5,000 |
| Grandstream | 2,000 |
| Snom | 1,000 |
| Polycom | 500 |
| Cisco, Fanvil | None. Names still show on calls |

Past that number, the rest are left off the phone, in order of name. A device profile with phonebook settings of its own keeps them. The file's address holds the company's provisioning secret, so no other company can fetch it.

### Chat System

Chat inside the company, at **Admin → Chat**: threads, rooms and queues.

---

## Monitoring & Reporting

### CDR (Call Detail Records)

![Call detail records](screenshots/tenant-cdr.png)

Call history with searchable/filterable views. At **Admin → Call History**.

- Filter by date range, caller, destination, duration, direction
- Export to CSV
- Stored in PostgreSQL (primary) with optional ClickHouse sync for analytics
- CDRs ingested from FreeSWITCH via `mod_xml_cdr`

### Notes and results on calls

People can write down what a call was about and how it turned out.

- **The results to pick from** are yours: **Admin → Call Results**. A new name also changes past calls. Past calls keep a result you remove. Without any, calls only take a note.
- **In the softphone**, the result and note are beside the call and stay after it until you press **Done** or the next call starts. What's written when the call ends is saved by itself.
- **Afterwards**, or for calls on a desk phone, open the call under **History** in the portal, or under **Admin → Call History**.
- **Who can**: people on the calls they made or got, and admins who manage call history. Everyone on a call sees the same note. If two people change it at once, the second is told and can replace it.
- **Finding them**: call history filters by result and searches notes. Both are in its CSV export. **Reports → By result** counts them.

Webhooks carry both: `cdr.created` has what was written during the call, and `call.updated` is sent when they change after it.

### Reports & Analytics

![Reports](screenshots/tenant-reports.png)

Pre-built reports at **Admin → Reports**:

| Section | What it shows |
|---|---|
| Totals and call volume | Calls, answer rate, missed calls and handle time, by hour, day or week |
| By result | Calls and talk time for each [result](#notes-and-results-on-calls), and calls without one. Shown once you have results |
| By extension and number | Calls each extension made (outside and inside), answered and missed, and its talk time; calls in to each phone number, how many were answered and put through to someone, and the last one. A row opens its call records |
| Queues | Callers answered, answered within a time you pick, hung up and sent on, with waits, by queue, day or hour of the day; each agent's calls and talk time; what callers answered in surveys; the last callers who hung up waiting |
| Call quality | MOS, packet loss and post-dial delay, by day, extension, carrier or codec, and the worst calls |

Every section follows the dates at the top and has a CSV export. Days and hours are in the tenant's time zone (**Settings**), also in the date filter of the call records.

A call to a ring group or queue counts for the extension that answered it, and isn't missed by the others. If a call was sent on, it counts for the last extension that picked it up. Calls from before the upgrade that added this (2026-12-30) are filled in from their call history, where they have one.

A caller who goes from one queue to another counts once in each. Someone who asks to be rung back never joins the queue: they are counted apart, and their call counts for the agent who spoke to them. Queue figures start from the upgrade that added them (2026-12-30).

### Operator Panel

![Operator panel](screenshots/tenant-operator-panel.png)

Real-time view of all extensions and their states (idle, ringing, busy, on hold, DND, offline). Available at **Admin → Operator Panel**.

Each active call has these buttons:

- **Transfer** sends someone on the call to an extension, a queue or an outside number. If one person is outside, they are the one who moves; between two colleagues you choose. The colleague left behind is hung up, and the transfer follows that colleague's call permissions, as if they had made it. A number that isn't allowed is refused and the call goes on; one that nothing answers is checked with you first. A caller who is waiting alone, for example in a queue or a parking slot, can be sent on too.
- **Park** puts the caller in the first free parking slot and shows the slot and the code that picks the call up. If nobody does, it goes back to the extension that had it, as set in the parking settings.
- **Record** starts and stops a recording. A call that is recorded automatically stays recorded.
- **Listen in** rings a phone you choose. When you answer, you hear the call. **Whisper** lets only your colleague hear you, and **Join in** lets everyone hear you. Only extensions with **Monitor calls** turned on (on the extension or its profile) can be used, the same as for `*33`, `*34` and `*35`. The call's history shows who listened, and from the panel, which admin.

### Live Operations

- **Operator Panel**: every call in progress, and who is free
- **Wallboard**: queues, waiting callers and agents
- **Conferences**, then a room's live view: who is in it, with mute, remove, lock and record

### Audit Log

![Audit log](screenshots/tenant-audit-log.png)

**Admin → Audit Log**, and **System → Audit Log** for the whole server. Changes are logged with:
- Timestamp
- User who performed the action
- Action type
- Target resource
- The new values, and the old ones where known

### System Monitoring

![Infrastructure](screenshots/system-infrastructure.png)

- **Servers**: which server works and which wait. A [standby server](guides/STANDBY.md) has a copy of the database and files, and the page says whether both are up to date. One server works at a time, and a waiting one answers `/api/health` with 503, unless several [share the load](guides/SHARED_LOAD.md): then the page shows each one's calls, sign-ins and tenants
- **System Status**: FreeSWITCH status, ESL connection, database health
- **System Stats**: Active calls, registrations, uptime
- **System Logs**: live log lines from FreeSWITCH and CallSign, with a box for FreeSWITCH commands (each one is recorded in the audit log)
- **Grafana**: Preconfigured dashboards via Loki log aggregation

---

## User Portal

![Softphone](screenshots/portal-softphone.png)

End users access the user portal at `/` after logging in with extension credentials.

Available features:
- **Softphone**: WebRTC dialer with call controls (answer, hold, transfer, mute, DTMF)
- **Messages**: Texts, for people who have a texting number
- **Voicemail**: Listen to messages, mark read/unread, delete
- **Conferences**: Join rooms, and make your own
- **Fax**: Send/receive faxes, view inbox/outbox
- **Contacts**: Your own contacts, and the company's shared ones. Their names show on calls
- **Recordings**: Listen to and download call recordings
- **History**: View call history with search/filter
- **Settings**: Call handling, voicemail PIN, password, app and notifications
