# Backup and restore

**Status:** design, 2026-12-24. Not built. Last open item of the parity backlog (`FEATURE_PARITY_PLAN.md` step 8).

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

- `manifest.json`: CallSign version, schema version (the last `app_migrations` entry), created at, scope (`system` or `tenant:<domain>`), file list with sizes and SHA-256, and whether files are included.
- `db/`: for a system backup, a `pg_dump --format=custom`; for a tenant export, one JSON file per table with that tenant's rows (so it can be remapped and imported into a newer schema).
- `files/`: voicemail, recordings, faxes and tenant audio, under their paths relative to the roots above.

Optional encryption: age (X25519) to a public key set by the system admin, so an archive on S3 is useless without the private key, which never lives on the server.

## 4. Order of work

1. **System backup now and on a schedule**: `pg_dump` plus files into an archive in `BACKUP_PATH`; keep the last N (default 7); a System → Backups page that lists them with size, status and a download, and runs one now. Checksums in the manifest; a failed backup says why.
2. **Restore command** with a dry run (checks the manifest, the checksums, the schema version and that `ENCRYPTION_KEY` opens a connector secret), then the real restore; documented in `SETUP_AND_USAGE.md`. Tried on a fresh test stack.
3. **Off-site targets:** S3-compatible upload (endpoint, bucket, prefix, keys encrypted like other secrets, egress-guarded), retention there too, and age encryption.
4. **Tenant export** (configuration only first, then files and history as options), downloadable from the tenant's page.
5. **Tenant import** with id remapping, a preview of what will be created, and a refusal for a domain or numbers already in use.

## 5. Questions to settle before step 1

- Is S3-compatible storage needed from the start, or is local disk plus download enough at first?
- Should call recordings be in the scheduled backup by default? They can dwarf everything else; a switch per backup (and per tenant export) seems right.
