# Backup and restore

**Status:** all five steps built, 2026-12-24 (§4): backups, the restore command, encrypted off-site copies, and tenant export and import. This was the last open item of the parity backlog (`FEATURE_PARITY_PLAN.md` step 8).

## 1. What there is to keep

| What | Where | Notes |
|---|---|---|
| Configuration and history | Postgres (`callsign` database) | Tenants, extensions, routing, IVRs, settings, CDRs, texts and their attachments (stored in the database), fax jobs, API keys (hashed), connector secrets (encrypted with `ENCRYPTION_KEY`) |
| Voicemail | `/var/lib/freeswitch/storage/voicemail/default/<domain>/…` | Messages and greetings |
| Call and conference recordings | `/var/lib/freeswitch/recordings/…` | Often the largest part |
| Faxes | `/var/lib/freeswitch/storage/fax/…` | Received and sent documents |
| Tenant audio | `MEDIA_PATH` (`/usr/share/freeswitch/sounds`): uploaded prompts, music on hold, TTS greetings and cache | Stock sound packs aren't backed up; the TTS cache can be rebuilt |
| Generated config | `/etc/freeswitch` (sip profiles, directory, dialplan written from the database) | Rebuilt from the database on start, so not needed |
| Secrets | `.env`: `JWT_SECRET`, `ENCRYPTION_KEY`, database password | **Not in the backup.** Without the same `ENCRYPTION_KEY`, restored connector and provider secrets can't be read |

## 2. Two jobs, for two people

1. **System backup** (system admin, disaster recovery): the whole install, on a schedule, kept N days, to local disk or S3-compatible storage. Restore is a command run on a fresh install (`callsign restore <archive>`), not a button: it replaces everything, and the API can't restore the database it's running on.
2. **Tenant export / import** (system admin, or a reseller later): one tenant's configuration and, optionally, its voicemail, recordings, faxes and texts, as one archive. Moves a customer to another server, or keeps a copy before a big change. Import creates the tenant under a new id and remaps every reference; it refuses a domain already in use.

## 3. Archive format

One `.tar.zst` per backup:

- `manifest.json`, the **last** entry (it lists every other entry's checksum, so it's written once they're in): format version (1), scope (`system`, later `tenant:<domain>`), created at, host, whether recordings are in, the folders taken, and every file with its size and SHA-256. CallSign has no version number or migration table yet, so the manifest can't name a schema version; restore will compare tables instead.
- `db/`: for a system backup, a `pg_dump --format=custom`; for a tenant export, one JSON file per table with that tenant's rows (so it can be remapped and imported into a newer schema).
- `files/<folder>/…`: `voicemail`, `fax`, `recordings`, `tenant-audio` (sounds `tenants/`), `greetings`, `tenant-music` (sounds `music/tenants/`), `shared-audio` (the system admin's recordings, sounds `shared/media/`), `server-music` (the server's hold music, without the pieces that come with FreeSWITCH) and `replaced-prompts` (sounds `replaced/new/`), each under its path relative to that folder.

Off-site copies are encrypted with [age](https://age-encryption.org) (X25519) to public keys the system admin sets, so a copy in the bucket is useless without the private key, which never lives on the server. They are standard `.age` files: `age -d -i backup-key.txt` opens one without CallSign, and the restore command opens it with `--identity`. Local archives aren't encrypted: they sit beside the database they hold.

## 4. Order of work

1. ✔ **System backup now and on a schedule** (built 2026-12-24):
   - `pg_dump --format=custom` (the API image now has the Postgres 17 client, which dumps the 15 and 16 servers too) plus the folders above, into `callsign-YYYYMMDD-HHMMSS.tar.zst` in `BACKUP_PATH` (default `/var/lib/callsign/backups`, in the API's storage volume), mode 600. Written under a hidden `.part` name and renamed when complete, so a half-written archive is never listed.
   - Schedule (`backup_settings`, one row): on by default, nightly at 02:00 server time, the last 7 kept, recordings in. Pruning keeps the newest N finished backups and any failures since the oldest of them. One backup at a time; a backup a restart interrupted is marked failed and its partial files removed.
   - **System → Backups** page: the schedule (its hour shown with the server's time zone, since the list is in the viewer's), Back up now, the folder and its free space, and the list (started, by hand or scheduled, status with the reason for a failure, size, what it holds), with Download and Delete. It follows a running backup.
   - Downloads use a signed link that works for 5 minutes (`POST /api/system/backups/:id/link`, then `GET /api/backups/download/:token`), so the browser streams the archive instead of holding it in memory.
   - Tried on the test stack: a backup of the database and 22 files in under a second; the archive opens with plain `tar`, its checksums match, and `pg_restore --list` reads the dump. Saving the schedule, Back up now (recordings left out) and Download from the page all work.
   - API: `GET/POST /api/system/backups`, `PUT /api/system/backups/settings`, `DELETE /api/system/backups/:id` (system admins).
2. ✔ **Restore command** (built 2026-12-24): `callsign-api restore [--dry-run] [--yes] [--force] <archive>`, run in a one-off API container with the API stopped. Steps in `SETUP_AND_USAGE.md` §7.
   - **Check** (always first; all of `--dry-run`): reads the whole archive; every file against the manifest's size and SHA-256, nothing missing or unlisted, no entry outside the archive's tree, a format it knows; `pg_restore --list` reads the dump; then this server's `ENCRYPTION_KEY` and `ENCRYPTION_SALT` are tried on up to 20 sealed (`enc:`) values in the dump's data. Wrong key or none: refused, naming the fix. Nothing sealed: noted, not refused.
   - **Restore:** refused while anything else is connected to the database (`--force` overrides); asks for `RESTORE` unless `--yes`. `pg_restore --clean --if-exists` writes the SQL and `psql --single-transaction -v ON_ERROR_STOP=1` runs it, so an error changes nothing. Between them, settings a newer `pg_dump` writes that an older server rejects are dropped (17's `SET transaction_timeout` on a 15 or 16 server, found trying it live); table data is never touched. Then files are written over the folders they came from (by folder name, so paths can differ between servers), each checked again and renamed into place.
   - Tables and files the backup doesn't have are left, so a fresh install is the clean target. Backups listed whose archive isn't on the server are marked; one a restart (or a restore of a dump taken mid-backup) cut short is marked failed and says so.
   - Tried on the test stack: a backup restored into an empty database and fresh volumes, from a one-off container; all 137 tables match the original's row counts and the 22 files are in place. A wrong key and a busy database were refused with nothing changed, and restoring again over a changed database put the backup's rows back.
3. ✔ **Off-site copies** (built 2026-12-24):
   - Any S3-compatible storage (AWS S3, Backblaze B2, Wasabi, Cloudflare R2, MinIO…): endpoint, region, bucket, optional folder, path-style or virtual-host addressing, access key and secret key. A small Signature V4 client in the standard library (`services/backup/s3.go`): one request for a small archive, a multipart upload in 16 MB parts otherwise, aborted on any failure. The endpoint is a system admin setting, so it may be a private address (MinIO on the LAN); it isn't run through the tenant egress guard.
   - The secret key is stored sealed (`SealSecret`, `ENCRYPTION_KEY`) and never sent back: the page shows that one is saved, and a save without one keeps it.
   - Each finished backup is encrypted to the age public keys (one per line; pasting a private key is refused) while it streams up as `<folder>/callsign-YYYYMMDD-HHMMSS.tar.zst.age`, before the next backup may start. Without a key it goes up as it is. The list shows each backup's copy: uploading, uploaded (encrypted or not), failed with the reason and **Upload again**, or removed from storage. **Test** writes, lists and deletes a small file with the settings on the page, before saving.
   - Retention there: the newest N copies (default 30) are kept; only objects named like CallSign backups, directly in the folder, are ever deleted. A backup whose local archive is pruned but whose copy is still there stays listed as "Off-site only" until the copy goes too.
   - An upload a restart interrupted is marked failed.
   - Tried with MinIO on the test stack: Test passed, and a wrong secret was refused with the service's own message (so the signing is checked by a real server). Three backups uploaded encrypted, with the oldest copy pruned and an unrelated file in the folder left alone. A copy downloaded from MinIO passed `restore --dry-run --identity`, and without the key the command asked for it.
4. ✔ **Tenant export** (built 2026-12-24): System → Tenants → a tenant → Export.
   - What's taken:
     - **Always:** the tenant's setup, meaning every table with a `tenant_id` (soft-deleted rows left out). Tables without one are taken through their parent row: dialplan details, extension settings, chat queue agents and room members, device lines, and settings and module states at tenant or extension scope. The tenant's own audio and music folders (`sounds/tenants/<id>`, `sounds/music/tenants/<id>`) come too.
     - **History, if asked:** calls, texts, faxes, voicemail messages, transcriptions, audit log, plus the voicemail (`voicemail/default/<domain>`) and fax (`fax/<id>`) folders.
     - **Call recordings, if asked:** `recordings/<domain>`; asking for them brings history too.
     - **Never:** live state (registrations, presence, queues of work in flight, conference sessions).
     - A table added later is taken as setup unless it's listed otherwise (`services/backup/export.go`).
   - Format: `db/<table>.json` (a JSON array of rows, column → value) and `files/<root>/…`, with `manifest.json` last. The manifest has scope `tenant:<domain>`, every entry's checksum, and a `tenant` block: id, domain, name, tenant profile name, rows per table, and which columns held sealed secrets.
   - Sealed credentials are opened so another server can seal them with its own `ENCRYPTION_KEY`. The whole file is therefore always encrypted, with age to a passphrase the admin types (at least 12 characters, never stored). `age -d` opens it without CallSign.
   - Runs in the background, one at a time. Exports are kept for 3 days in `BACKUP_PATH/exports` and are downloaded by a signed 5-minute link. That link is signed under a key of its own, so it never opens a backup.
   - Tried on the test stack's tenant: every tenant table's row count matched a direct count in Postgres, except the live-state tables skipped on purpose. All entries matched their checksums, no sealed value was left, and a setup-only export from the page left out exactly the history rows.
   - A tenant whose domain was renamed keeps its voicemail and recordings under the old domain's folder, so an export by the new domain doesn't find them. That's an older gap in domain renames, not in export.
5. ✔ **Tenant import** (built 2026-12-24): System → Tenants → Import Tenant.
   - **Upload:** the page uploads the file in 8 MB pieces (the API takes at most 25 MB a request) to `BACKUP_PATH/imports`. An upload is kept a day; a wrong passphrase doesn't mean uploading again.
   - **Preview:**
     - It decrypts the file with the passphrase, checks every entry against the manifest, and writes the tables to a work folder that's removed afterwards.
     - It refuses any value that would repeat a unique index not scoped to a tenant: the domain, phone and texting numbers, user names and email addresses, phones' MAC addresses, API key prefixes. These are read from the database's indexes, so a new one is covered without a code change.
     - It then runs the whole import in a transaction that's rolled back, so it hits every problem the real import would.
     - It shows what will be created, what blocks it, and warnings.
   - **Import:** the same steps, committed, then the files are written; this runs in the background.
   - **Renumbering:**
     - Every row gets a new id from its table's sequence.
     - References are renumbered: the database's declared foreign keys, plus the undeclared ones listed in `services/backup/refs.go`. A few columns point at different tables depending on a type column (setting scope, chat sender); those follow that column.
     - Destinations (a type and a target: numbers and their caller rules, ring group timeouts, queue exits, time conditions, call flows, IVR options and flows) are renumbered when the target is an id: always for a fax box, and in older data for other items. A target that's an extension number stays as it is, and no new row gets that number as its id, since an id is tried before a number (`services/backup/destinations.go`).
     - Sounds stored as `recording:<id>` (IVR greetings, flow nodes and playback keys, broadcasts, wake-up calls) follow the recording's new id. One whose recording isn't in the export is cleared, with a warning, so it can't play another recording that gets that id (`services/backup/sounds.go`).
     - References to rows outside the tenant (its tenant profile, number groups, the admin user, a shared provider) were named in the export (`system_refs`) and are matched by name here. One with no match is cleared, with a warning.
     - Every UUID is renewed wherever it appears: UUID columns, JSON, dialplan XML, and folder names in the files.
     - Paths containing the tenant's id follow the new id.
     - Credentials are sealed with this server's key.
     - Columns or tables this server doesn't have are left out, with a warning.
   - Rows are written parents first, by the foreign keys the database enforces. A key pointing at its own table is set after the rows exist.
   - Tried on the test stack's Postgres:
     - Tenant 1's export (history and recordings) was imported into a copy of the database with that tenant removed.
     - Every tenant table matched the original row for row (live-state tables skipped on purpose), references resolved to the new tenant's rows, UUIDs were new, credentials came across, and the fax files arrived under the new id.
     - On the original server, the preview listed the domain, both texting numbers and the API key as in use. A wrong passphrase was refused, and the retry reused the upload.
   - The live test also showed that the audit log recorded the export passphrase, because its redaction matched "password" but not "passphrase". Fixed: the word is redacted now, and a one-time migration scrubs entries already written.

## 5. Settled

- Local disk plus download first; S3-compatible storage is step 3.
- Encryption uses the `filippo.io/age` library (BSD-3), not code of our own, so copies are standard `.age` files that open without CallSign.
- Call recordings are a switch, on by default.
