# More than one server

**Status, 2026-12-31:** steps 1 and 2 of 5 are built: the base, and the standby server ([how to use it](guides/STANDBY.md)).

Two things people mean by "multi-server", as two setups. An install uses neither, either or both.

| | Standby server | Shared load |
|---|---|---|
| For | carrying on when a server or its site is lost | more tenants and calls than one server takes |
| Servers | one works, one waits with a copy of everything | several work, each with its own tenants |
| Database | each has one; the standby's follows the main one | one, used by all |
| When a server is lost | the standby takes over all of it | the others keep their tenants; the lost one's are moved |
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

## Shared load (steps 3 and 4)

- **Each tenant has a home server**, chosen on the tenant's page. New ones go to the server with the fewest extensions. With one server there is nothing to choose.
- **Every server works, on its own tenants.** Each job is one of two kinds:
  - for a tenant, done by its home server: wake-up calls, broadcasts, callbacks, on-call alerts, faxes, transcription, parking, conferences, retention of recordings;
  - for the system, done by the server with the lease: call record sync, webhooks, texts, number lists, database backups.
- **Each server gets only its tenants' configuration:** queues, trunks and phones' sign-ins. A phone that asks the wrong server is refused, and the page says which phones do.
- **Phones find their server by the tenant's domain**, which points at it. The browser phone and the phone settings use the domain too.
- **One admin site.** What it asks FreeSWITCH (live calls, hang up, sign-ins, trunk status, recordings and other files) is passed on to the tenant's server, over HTTPS with a key the servers share. This is the largest part: about 50 files talk to FreeSWITCH today, through one client, so that is where it's passed on.
- **Changes** are told to the other servers, which keep parts of the configuration in memory.
- **Calls from carriers** may reach any server. One that isn't the number's home sends the call on to the one that is, with the caller and the trunk it came from, and drops out of the audio where the carrier allows it. A carrier that lets numbers be pointed at different addresses needs none of that.
- **Provider trunks that sign in** do so from one server, chosen on the trunk; the other servers' calls go out through it. Trunks known by address work from every server the carrier has on file.
- **Moving a tenant:** its calls are allowed to end, files are copied, the home is changed, and phones are told to sign in again after the DNS change.

## Steps

1. ✔ **The base** (2026-12-30): the lease, waiting servers, the Servers page.
2. ✔ **Standby** (2026-12-31): `standby.sh`, the link, copying files, the takeover, the old server staying out, the state on the Servers page, and the guide. Tried with two full servers: the main one killed during a call (24 seconds until FreeSWITCH took calls; a wait that was 15 of them has gone since), a planned move back (4 seconds), a forced takeover, both starting at once, and an old server cut off and linked again. Not tried: two real machines, DNS and certificates moving, real phones and carriers, and a lot of data. Open: telling admins by email when the standby stops copying.
3. **Tenants on servers:** the home server, jobs and configuration by server, the admin site reaching each server.
4. **Calls between servers:** carrier calls passed on, trunks that sign in from one server, moving a tenant.
5. **Both together:** a lost server's tenants moved to the others at once, and takeover without an admin, with a third machine.

## Still to check

- Whether FreeSWITCH can pick up calls in progress on the standby (`sofia recover`). It needs the same address on both and a shared store of call state, so at best it helps two servers on one network.
- How desk phones behave when their server's address changes in DNS during a sign-in.
