# Several servers sharing the load

Two or more CallSign servers that work at once, on one database. Each tenant lives on one of them: its phones, calls, queues, trunks and files are all there. Why it works this way: [MULTI_SERVER_DESIGN.md](../MULTI_SERVER_DESIGN.md).

Use it when one server isn't enough. To carry on when a server is lost, use a [standby](STANDBY.md) instead: a server that shares the load can't have one yet, and **when one of these is lost, its tenants can't call until it's back or you [move them](#when-a-server-is-lost)**. The others go on, and one of them has [copies](#copies-of-each-others-files) of their files.

It is off until you set `SERVER_ADDRESS`.

## What you need

- Servers with Docker and FreeSWITCH installed the same way, the same CallSign version, and for a copy of the database the same kind of processor.
- One PostgreSQL that all of them reach. It can be the first server's. Nothing works while it is down, so give it [a copy](#a-copy-of-the-database) on another server.
- Disk space for each other's files: every server holds its own tenants' and, as copies, those of the server before it.
- A private network or VPN between them, with these open to **the other servers only**:

| Port | For |
|---|---|
| 5432/tcp | the database. The bundled one isn't encrypted; for one that is, set `POSTGRES_SSLMODE=require` |
| 8090/tcp | requests and files between the servers (encrypted; each proves it has the same secrets) |
| 5080/udp | calls passed from one server to another. FreeSWITCH's audio ports have to be open between them too |

- Carriers that know your address: give them every server's.
- Calls between servers aren't encrypted, so use a private network or a VPN if their connection isn't yours.
- The servers' clocks have to agree within a few minutes. Any time service does.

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

Start it as usual. **System → Servers** then shows both working, and says so if one can't send calls to the other.

Servers send each other calls at the address FreeSWITCH's external SIP profile is on. If the others can't reach that one, for example behind NAT, set `SERVER_SIP_ADDRESS` to one they can (an address, or `address:port`).

## Tenants and their servers

- **A new tenant** goes to the server you choose in the setup wizard, or to the one with the fewest extensions. It can be [moved](#moving-a-tenant) later.
- **Its SIP domain has to point at its server** in DNS. Phones, the browser phone and phone settings use it. A phone that asks the wrong server is refused.
- **The admin site** works from any server and reaches the others. Point its own domain at any of them. System Logs, SIP Profiles and Config Inspector show one server at a time: choose it at the top, or open them from the Servers page.
- **Carriers** can send a number's calls to any server. One that gets a call for another's tenant passes it on, and stays in the call. So send them to the tenant's own server where you can: then the call doesn't depend on a second one.
- If the tenant's server can't be reached, the answer is "503 Service Unavailable", at which most carriers try the next address you gave them.

## Being told

System admins with an email address get an email when something is wrong for more than 5 minutes, and another when it has been over for 5: a server is down, can't send calls to another, or can't copy its tenants' files, or the copy of the database doesn't follow. This needs an email server under **System → Global Settings**. While the database itself is down, no server can send any: have something outside watch the site too.

## Moving a tenant

**System → Tenants → the tenant → Server**, and choose where to. To empty a server, use **Move its tenants…** on the Servers page.

1. Its files are copied while it goes on working. Until the next step you can cancel.
2. It moves as soon as nobody is on a call, or right after the copy, which cuts calls off. The new server takes its calls from then on, and the old one signs its phones out.
3. What its last calls left on the old server is fetched. Its files there are deleted, unless that server now keeps the copies.

What you do:

- **Before:** shorten the TTL of its SIP domain's DNS record, a day ahead.
- **Right after:** point the domain at the new server. Phones come back once they see the change and sign in again.
- Have your carriers send its numbers' calls to the new server when it suits you. Until then the old one passes them on.

A move goes on by itself after a restart of either server.

## Copies of each other's files

Each server keeps copies of another one's tenant files: voicemail, recordings, faxes, greetings and music. It is the next one by name, and the last one's are on the first. With two servers, each has the other's. **System → Servers** says where a server's copies are and when they were last checked.

- They are brought up to date about every minute. What is deleted is deleted from the copies too.
- They leave 2 GB free on the disk. When there isn't room, the Servers page says so.
- A server that is down keeps its role. Remove it from the list if it won't come back, and the next one takes over.
- **A server whose disk was replaced** gets its files back from the copies by itself. This doesn't work for a disk put back to an earlier state, such as a virtual machine's snapshot: files made since then count as deleted. Take the API down on the server with the copies first, and save them.
- `KEEP_COPIES=false` in a server's `.env` keeps it from holding any. The next one does instead.

They aren't backups: a file deleted by mistake is gone from them within a minute.

## A copy of the database

All servers use one database. A copy on another of them is brought up to date all the time, and can take its place.

1. **On the server with the database**, with the other's address and then its own:

   ```bash
   ./standby.sh allow-database 10.0.0.12 10.0.0.11
   ```

   The API starts again: calls in progress go on, but for some seconds new ones can't start.
2. Let all the servers reach port 5432 on both, and nobody else.
3. **On the server for the copy**, with the `callsign-database.tar` the first one made, copied there in a safe way (`scp`):

   ```bash
   ./standby.sh join-database callsign-database.tar
   ```

   The PostgreSQL that came with that server becomes the copy. What was in it is kept in a Docker volume named `callsign_database_before_…`. Delete the file on both servers.
4. **On every other server**, put both addresses in `.env`, then run `docker compose up -d api`:

   ```
   POSTGRES_HOST=10.0.0.11,10.0.0.12
   ```

**System → Servers** shows whether the copy is up to date, and names a server that doesn't have both addresses. It isn't a backup: what is deleted is deleted there too.

The database now takes encrypted connections, so you can also set `POSTGRES_SSLMODE=require` on every server.

This is for a database that runs beside a CallSign server, from its `docker-compose.yml`. For one elsewhere, set up PostgreSQL's streaming replication yourself and list both addresses. `takeover-database` works with it if `POSTGRES_USER` may promote.

### When the database is lost

Nobody can sign in or start a call, but calls in progress go on. **On any server that still runs:**

```bash
./standby.sh takeover-database
```

It says how old the copy is, and asks first. All servers go over to it by themselves, within about 10 seconds. What was saved in the last moments before the loss can be missing, usually less than a second's worth. If the machine is gone with its tenants, [move those](#when-a-server-is-lost) next.

**The old database** isn't used when it comes back: each server remembers which was the latest, and waits rather than use an older one. Make it the copy, the same way as above: `allow-database` on the server that has the database now, `join-database` on the old one.

**To change on purpose,** stop the main one first with `docker compose stop postgres` there, then take over. Nothing is lost.

If the main one still runs and can't be stopped, `--force` takes over anyway. Servers that reach only the old one go on using it, and what they save is lost, so stop their APIs.

If the latest database is gone for good and only an older one is left, the API's log says it is out of date. To use it anyway, delete `/var/lib/callsign/database.json` in the API container of every server and start them again.

To stop having a copy, run `./standby.sh remove-database` where the main one is.

## Trunks

- **Known by your address:** works from every server.
- **Signs in with a username:** does so from one server, "Signs in from" on the trunk. Tenants on all servers use it, for calls out and in, through that server. While it is down, their calls take the route's second trunk, so make that one that signs in from another server or is known by your address. You can also have the trunk sign in from another server.
- **A tenant's own trunks** are on its server.

## What is where

| | |
|---|---|
| Settings, users, tenants, call history | the database, the same everywhere |
| Voicemail, recordings, faxes, a tenant's audio | its server, with copies on the next one |
| Shared audio, replaced prompts, phone firmware | every server, copied within a minute or so |
| Done once for all servers (number lists, webhooks, ClickHouse) | the server that leads, shown on the Servers page. Another takes over within half a minute when it is lost |
| Blocked addresses, limits on sign-in attempts | counted by each server |

**Backups:** every server makes its own at the hour you set, of the whole database and its own tenants' files, without the copies. Off-site copies go to a folder with the server's name. The Backups page lists all of them, and "Back up now" backs up the server you are on.

## When a server is lost

Its tenants can't call, trunks that sign in from it don't work, and their pages say which server isn't running. Everything else goes on. First make sure that it is really down: one that runs but can't reach the database still has its phones.

**Move its tenants**, with **Move its tenants…** on the Servers page. It suggests the server that has copies of their files. They work there at once, with their files as of the last copy, and their domains have to point there. On another server they work at once too, and their files are fetched from the copies.

What came in after the last copy, usually less than a minute, follows by itself when the lost server is back. If it never comes back, remove it from the list, which gives that up.

**Or bring the server back** on another machine:

1. Set it up as above, with the lost server's `SERVER_NAME` and its own `SERVER_ADDRESS`.
2. Start it, and point the tenants' domains at it. Its files come back from the copies within a few minutes, or longer when there are many.

**Without copies** (`KEEP_COPIES=false`, or no room for them), files come from the lost server's last backup. Copy it to the server that has the tenants now, and run this there:

```bash
docker compose run --rm api ./callsign-api restore --files-only /var/lib/callsign/backups/callsign-20261224-020000.tar.zst
```

`--files-only` leaves the database alone, which the others are using. Voicemail and recordings made since that backup are listed but can't be played.

Restoring the **database** from a backup affects all servers: stop the API on all of them first.

## Going back to one server

Move all tenants to the server that stays, and wait until the moves are complete. Stop the other servers and remove them on the Servers page, then empty `SERVER_ADDRESS`. A server that works alone takes every tenant in the database, also those whose files it doesn't have.
