# Several servers sharing the load

Two or more CallSign servers that work at once, on one database. Each tenant lives on one of them: its phones, calls, queues, trunks and files are all there. Why it works this way: [MULTI_SERVER_DESIGN.md](../MULTI_SERVER_DESIGN.md).

Use it when one server isn't enough. To carry on when a server is lost, use a [standby](STANDBY.md) instead: a server that shares the load can't have one yet, and **when one of these is lost, its tenants can't call until it's back**. The others go on.

It is off until you set `SERVER_ADDRESS`.

## What you need

- Servers with Docker and FreeSWITCH installed the same way, and the same CallSign version.
- One PostgreSQL that all of them reach. It can be the first server's, but then nothing works while that server is down; a machine of its own is better.
- A private network or VPN between them, with these open to **the other servers only**:

| Port | For |
|---|---|
| 5432/tcp | the database. The bundled one isn't encrypted; for one that is, set `POSTGRES_SSLMODE=require` |
| 8090/tcp | requests and files between the servers (encrypted; each proves it has the same secrets) |

- Carriers that know your address: give them every server's.

## Set it up

**On the server you have**, back up first. Then in `.env`:

```
SERVER_NAME=pbx1
SERVER_ADDRESS=10.0.0.11
```

`SERVER_ADDRESS` is where the other servers reach this one. Start the API again (`docker compose up -d api`). Its tenants are now assigned to `pbx1`, so do this one first and wait until the site is back. **Keep the name**: tenants are assigned to it.

**On each new server**, start from a copy of the first one's `.env`, which holds secrets, so copy it in a safe way. `JWT_SECRET`, `ENCRYPTION_KEY` and `ENCRYPTION_SALT` have to be the same everywhere. Change:

- `SERVER_NAME` and `SERVER_ADDRESS` to its own
- `POSTGRES_HOST` to the database's address
- `FREESWITCH_PUBLIC_IP` to its own, if it is behind NAT
- `CLICKHOUSE_HOST` to the first server's, if you use ClickHouse

Start it as usual. **System → Servers** then shows both working.

## Tenants and their servers

- **A new tenant** goes to the server you choose in the setup wizard, or to the one with the fewest extensions. It can't be moved to another one yet.
- **Its SIP domain has to point at its server** in DNS. Phones, the browser phone and phone settings use it. A phone that asks the wrong server is refused.
- **The admin site** works from any server and reaches the others. Point its own domain at any of them.
- **Carriers** should send a number's calls to its tenant's server. A server that gets a call for another's tenant answers "503 Service Unavailable", at which most carriers try the next address you gave them.

## Trunks

- **Known by your address:** works from every server.
- **Signs in with a username:** does so from one server, "Signs in from" on the trunk. Only tenants on that server can use it, for calls out and in. For other servers, ask the carrier for another account, or for a trunk by address.
- **A tenant's own trunks** are on its server.

## What is where

| | |
|---|---|
| Settings, users, tenants, call history | the database, the same everywhere |
| Voicemail, recordings, faxes, a tenant's audio | its server only |
| Shared audio, replaced prompts, phone firmware | every server, copied within a minute or so |
| Done once for all servers (number lists, webhooks, ClickHouse) | the server that leads, shown on the Servers page. Another takes over within half a minute when it is lost |
| Blocked addresses, limits on sign-in attempts | counted by each server |

**Backups:** every server makes its own at the hour you set, of the whole database and its own files. Off-site copies go to a folder with the server's name. The Backups page lists all of them, and "Back up now" backs up the server you are on.

## When a server is lost

Its tenants can't call, and their pages say which server isn't running. Everything else goes on. To bring them back:

1. Set up a machine as above, with the lost server's `SERVER_NAME` and its own `SERVER_ADDRESS`. Don't start the API yet.
2. Copy the lost server's last backup to it, and put back its files. `--files-only` leaves the database alone, which the others are using:

   ```bash
   docker compose run --rm api ./callsign-api restore --files-only /var/lib/callsign/backups/callsign-20261224-020000.tar.zst
   ```

3. Start it, and point the tenants' domains at it.

Voicemail and recordings made since that backup are listed but can't be played.

Restoring the **database** from a backup affects all servers: stop the API on all of them first.

## Going back to one server

Delete the tenants on the other servers, or [export and import](../SETUP_AND_USAGE.md#7-backups-and-restore) them. Stop those servers and remove them on the Servers page, then empty `SERVER_ADDRESS`. A server that works alone takes every tenant in the database, also those whose files it doesn't have.
