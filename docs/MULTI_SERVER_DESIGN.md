# More than one server

**Status, 2026-12-31:** steps 1 to 4 of 5 are built: the base, the standby server ([how to use it](guides/STANDBY.md)), and tenants on several servers ([how to use it](guides/SHARED_LOAD.md)). In step 4, servers pass calls on to each other. Of step 5, servers that keep copies of each other's files and a copy of the database they share.

Two things people mean by "multi-server", as two setups. An install uses neither, either or both.

| | Standby server | Shared load |
|---|---|---|
| For | carrying on when a server or its site is lost | more tenants and calls than one server takes |
| Servers | one works, one waits with a copy of everything | several work, each with its own tenants |
| Database | each has one; the standby's follows the main one | one, used by all |
| When a server is lost | the standby takes over all of it | the others keep their tenants; an admin moves the lost one's |
| Calls in progress there | drop | drop |

Both together: the servers that share the load, with a standby for the database.

## What FreeSWITCH keeps to itself

FreeSWITCH holds most of what makes a PBX in its own memory, on one server:

| Function | Where it lives | Across two servers |
|---|---|---|
| Phone and browser sign-ins | sofia's own database | The other server can't ring them |
| Lamps, presence, message waiting | subscriptions in sofia | Only the server a phone subscribed to can light its lamps |
| Conferences | mod_conference | The same room number on two servers is two rooms |
| Parked calls | mod_valet_parking | A slot is empty on the other server |
| Queues and agents | mod_callcenter | Each server would hold a queue of its own, and offer an agent two calls |
| Call limits (extension, tenant, trunk) | mod_hash | Each server counts only its own calls |
| Transfer, pickup, listen in, record, hang up | the call's own channel | Only on the server that has the call |
| Live captions, call control by the API | the event socket | The API has to be connected to that FreeSWITCH |
| Trunks that sign in | sofia gateways | Signed in from two places, a carrier rings one or the other |
| Faxes | mod_spandsp, in the call | End with the call |
| Voicemail, recordings, faxes, prompts, music | files | Not there unless copied |
| Dial plan, extensions, settings | asked from the API | The same everywhere already |

There are ways to share some of these (sign-ins in a shared database, limits over the event socket). None covers conferences, parking or queues, and each adds something that has to work for a phone to ring. So CallSign doesn't spread a tenant over servers:

> **A tenant lives on one server.** Its phones, trunks, queues, rooms, parked calls and files are all there, so every feature works as it does on a single server.

Tenants don't call each other's extensions, so hardly anything crosses. What does: a call from a carrier to a server that isn't the number's (below).

Each server runs its own FreeSWITCH with its own API next to it, as now: the event socket, call control and files stay on the server, and a call never depends on the network between servers except through the database.

## The base both need (step 1)

**One server works against a database at a time.** The API does things that must happen once: ring wake-up calls, send voicemail notes, fetch faxes, back up, empty parking slots whose call is gone. A second one started by mistake would do them twice, and clear live state it can't see.

- The API holds a **lease**, one row in the database, renewed every 5 seconds. A server that starts without it waits, before it changes anything, and answers `/api/health` with 503 and `"status": "standby"`, so a proxy or load balancer skips it.
- Stopping gives the lease back, so a restart or upgrade isn't slowed. After a crash the next start waits until the lease runs out, up to 20 seconds.
- Times are compared by the database's clock, so servers' clocks don't matter.
- A working server that finds the lease taken stops, and starts again waiting.
- If the database can't be reached, the working server carries on: nobody else can take the lease either.
- A server whose database is a read-only copy also waits. When the copy is made a database of its own, it starts working. That is the standby's takeover.

System → Servers lists them, by `SERVER_NAME` or the machine's name.

## Standby server (step 2)

- **Database:** PostgreSQL's own streaming replication. The Servers page shows whether the copy is connected and how far behind it is.
- **Files:** the folders a backup takes are copied every minute, new, changed and deleted ones. If the working server suddenly has none in a folder, the standby keeps its own: that looks like a disk that isn't mounted.
- **The link:** each server answers the other on a port of its own (8090), over TLS with a key both make from `ENCRYPTION_KEY`. A server with other secrets, or without a key, isn't answered. There is no certificate to renew, and it doesn't depend on a domain.
- **Secrets:** the working server's `.env`, but for what is the standby's own. The website's certificate is requested again when the domain moves.
- **Takeover:** one command on the standby. It makes the database writable, and the waiting API starts working. FreeSWITCH starts then, or starts again if it was running, so that it reads its profiles and trunks.
- **Phones and carriers** follow the tenants' domains: change the DNS records, or move the address where both servers are on one network. Phones come back at their next sign-in, so its length decides how long that takes. Carriers that send calls to an address need the second one on file.
- **The old server coming back** still has a database that says it is the main one. PostgreSQL counts up a number, the timeline, each time a copy is made a database of its own. The two servers compare it, when they start and every 5 seconds: the lower one stops, signs its FreeSWITCH out of the trunks, and waits until its database has been made a copy again. An old server that can't reach the new one can't know, and works until it can.
- **By an admin, not by itself.** Two servers that can't see each other can't tell a lost server from a lost link, and two that both work ring phones twice and split the data. Doing it automatically needs a third machine to vote (step 5).

## Shared load (step 3)

- **Off by default.** A server shares when it has a `SERVER_ADDRESS`. One without never works beside others, and they wait for it, so a server set up wrong can't take tenants that aren't its own.
- **Each tenant has a home server**, chosen when it is made, or else the one with the fewest extensions. When sharing is turned on, the server that worked alone puts its name on every tenant, trunk and backup it has; others wait until it has.
- **Every server works, on its own tenants.** Each job is one of two kinds:
  - for a tenant, done by its home server: wake-up calls, broadcasts, callbacks, on-call alerts, texts, faxes, transcription, parking, conferences, retention of recordings;
  - for the system, done by the server with the lease, which leads: call record sync, event webhooks, number lists, tidying up.
- **Each server gets only its tenants' configuration:** queues, trunks and phones' sign-ins. A phone that asks the wrong server is refused.
- **Phones find their server by the tenant's domain**, which points at it. The browser phone and the phone settings use the domain too.
- **One admin site.** A request about a tenant is passed on whole to its server, which answers it as if it had been asked, so live calls, files and sockets need nothing of their own. The first idea, passing on only what goes to FreeSWITCH, would have touched about 50 files and still left the files on disk. It goes over the standby's link; each server is known by a key made from the shared secrets, and a request that was passed on isn't passed on again.
- **Changes** to the system's settings raise a number in the lease, which every server reads every 5 seconds; one that sees it change brings its SIP profiles, trunks and access lists up to date.
- **Shared files** (audio, prompts, firmware) are changed on the leading server and copied by the others. A server that hasn't copied them yet doesn't lead.
- **Backups:** each server its own, of the database and its files.

## Calls between servers (step 4)

- ✔ **Calls from carriers** may reach any server. One that isn't the number's home passes the call on to the one that is, with the caller and the name of the trunk. It answers 503 when that server can't be reached. A call passed on is never passed on again.
- ✔ **Provider trunks that sign in** do so from one server, chosen on the trunk. Calls of tenants elsewhere go out through it. A route's next trunk is tried at once when that server is known to be down. Trunks known by address work from every server the carrier has on file.
- ✔ **How they trust each other.** The calls are plain SIP between the external profiles. Each carries a pass: what the call may do (reach a tenant, or go out by one trunk), the number, the server it is for and the time, signed with a key made from the shared secrets. It is good for 5 minutes and only for that number and server. The address a call comes from isn't enough to use a trunk.
- **Who does what.** The tenant's server decides everything (rules, blocks, limits, caller ID, recording) and keeps the only call record. The other one only connects. It stays in the audio, so that no carrier has to accept audio from an address it doesn't know.
- **Whether a server can be reached** is asked every 5 seconds with a SIP OPTIONS request to the address it gives in its line in the database.
- ✔ **Copies of files.** The next server by name keeps a copy of each tenant's files, in the folders they would be in if the tenant lived there, so that taking over needs no copying.
  - A list per tenant (`COPIES_PATH`) says which files are copies. Only those are ever deleted, and only when they are unchanged, the tenant isn't being moved, and its server's disk is the one they came from.
  - Each folder has a mark, `.callsign-disk`. With another mark, files that are missing were lost, not deleted: the copies stay, and the tenant's server fetches them first.
  - After a takeover, a copy that was deleted meanwhile doesn't come again when the lost server is back.
  - After a move, the old server's files become the copies when it is the next one.
- ✔ **Moving a tenant.** The new server does it, over the link, and notes each stage in the database, so that it goes on after a restart:
  1. It copies the tenant's files while the tenant works on the old server, and waits for its calls to end if asked to. Until here it can be cancelled.
  2. It makes itself the tenant's home, has the old server end what is left there (calls, sign-ins, queues, trunks, music, open pages), then loads the same itself. The old one goes first, so that no trunk signs in twice.
  3. It copies what came in meanwhile, keeping its own newer files. The old server deletes only files that are still as they were copied, and the two repeat this until none is left.

  When the old server is lost, the move starts at 2, and 3 follows when that server is back. Its files are on the server that keeps the copies, or are fetched from it. A tenant's server can't be changed any other way.
- **Live system pages.** System Logs, SIP Profiles and the Config Inspector show one server, which the admin chooses; it is in the page's address (`?server=`). The request goes to that server like any other. Security shows each server's own blocking, and the dashboard adds up what is live on all of them.

## A copy of the shared database (step 5)

- **The same replication as a standby's**, from the main PostgreSQL to the one on another server, set up by the same script.
- **Every server has both addresses** in `POSTGRES_HOST` and finds the main one itself, so a takeover changes no setting. Each asks both every 3 seconds.
- **The highest timeline wins.** An old main database that comes back also says it is the main one, so the timeline decides, as between a standby pair. Each server writes down the highest it has seen (`/var/lib/callsign/database.json`), and with only an older one in reach it waits. Before anything is written down, a database that never was a copy isn't taken for the main one unless it is listed first.
- **Going over** closes all connections to the old one: one to a machine that vanished would otherwise hang for minutes. Nothing is restarted, so calls and open pages stay.
- **The clock** changes with the machine, so the takeover sets the times by which servers know each other to be running.
- **By an admin.** A server that still reaches only the old one can't know of the takeover. Without an admin it needs a third machine, as for a standby.

## Steps

1. ✔ **The base** (2026-12-30): the lease, waiting servers, the Servers page.
2. ✔ **Standby** (2026-12-31): `standby.sh`, the link, copying files, the takeover, the old server staying out, the state on the Servers page, and the guide. Tried with two full servers: the main one killed during a call (24 seconds until FreeSWITCH took calls; a wait that was 15 of them has gone since), a planned move back (4 seconds), a forced takeover, both starting at once, and an old server cut off and linked again. Not tried: two real machines, DNS and certificates moving, real phones and carriers, and a lot of data. ✔ Emails to system admins when a server or a copy is in trouble (2026-12-31), here and for servers that share the load.
3. ✔ **Tenants on servers** (2026-12-31): the home server, jobs and configuration by server, the admin site reaching each server. Tried with two full servers on one database: calls on both, a phone and a carrier call at the wrong one, a file and live sockets through the other one, and the leading server killed and started again (the other led after 20 seconds). Not tried: real machines and networks between them, DNS, real phones and carriers.
4. ✔ **Calls between servers:** ✔ moving a tenant (2026-12-31), tried with two full servers: waiting for a call, cutting one off, cancelling, the new server restarted meanwhile, and the old one killed. ✔ Calls between servers (2026-12-31), tried with two full servers and a stand-in for the carrier: in and out both ways, a trunk signed in on one, hidden callers, forwarding, a broadcast, and one server's FreeSWITCH stopped and started. Not tried: a real carrier, fax. ✔ Choosing the server on live system pages (2026-12-31), tried with two full servers, one of them stopped and started again.
5. **Both together:** ✔ servers that keep copies of each other's files, so that a lost server's tenants have theirs at once (2026-12-31). ✔ A copy of the shared database (2026-12-31), tried with two full servers: its machine cut off the network, the old one back, both ways round, and a planned change during a call. The servers were back 3 to 9 seconds after the takeover. Not tried: real machines, and a lot of data. To do: takeover without an admin, with a third machine.

## Still to check

- Whether FreeSWITCH can pick up calls in progress on the standby (`sofia recover`). It needs the same address on both and a shared store of call state, so at best it helps two servers on one network.
- How desk phones behave when their server's address changes in DNS during a sign-in.
