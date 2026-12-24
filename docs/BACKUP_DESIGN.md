# Backup and restore

**Status:** steps 1 and 2 built, 2026-12-24 (§4): backups and the restore command. Off-site copies and tenant export are next. Last open item of the parity backlog (`FEATURE_PARITY_PLAN.md` step 8).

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
- `files/<folder>/…`: `voicemail`, `fax`, `recordings`, `tenant-audio` (sounds `tenants/`), `greetings` and `tenant-music` (sounds `music/tenants/`), each under its path relative to that folder.

Optional encryption: age (X25519) to a public key set by the system admin, so an archive on S3 is useless without the private key, which never lives on the server.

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
3. **Off-site targets:** S3-compatible upload (endpoint, bucket, prefix, keys encrypted like other secrets, egress-guarded), retention there too, and age encryption.
4. **Tenant export** (configuration only first, then files and history as options), downloadable from the tenant's page.
5. **Tenant import** with id remapping, a preview of what will be created, and a refusal for a domain or numbers already in use.

## 5. Settled

- Local disk plus download first; S3-compatible storage is step 3.
- Call recordings are a switch, on by default.
