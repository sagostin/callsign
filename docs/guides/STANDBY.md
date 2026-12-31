# A standby server

A second CallSign server that keeps a copy of the first one's database and files. When the first is lost, you tell the standby to take over. Why it works this way: [MULTI_SERVER_DESIGN.md](../MULTI_SERVER_DESIGN.md).

**What you lose when the working server dies:** calls in progress, changes of the last moments, and voicemail, recordings and faxes of up to the last minute or so. Phones can't call until you have taken over and they have found the new server.

It isn't a backup. What is deleted on the working server is deleted on the standby too, so keep [backups](../SETUP_AND_USAGE.md#7-backups-and-restore).

## What you need

- A second server with Docker and about the same size as the first, best in another place, on the same kind of processor and the same CallSign version. Database copies only work between equal PostgreSQL versions, so upgrade both servers together: the standby first, then the working one.
- An address each can reach the other on. The working server lets the standby in on two ports, and **nobody else**; after a takeover it is the other way round, so open both both ways:

| Port | For |
|---|---|
| 5432/tcp | the database copy (encrypted, with a password made for it) |
| 8090/tcp | status and files (encrypted; each server proves it has the same secrets) |

- FreeSWITCH installed on the standby the same way as on the working server. If you changed files in `/etc/freeswitch` by hand, change them there too: they aren't copied.
- `SERVER_NAME` in `.env` on both, if the machines have the same name.

## Set it up

On the working server, with the standby's address and then its own:

```bash
./standby.sh allow 198.51.100.20 192.0.2.10
```

The API starts again: calls in progress go on, but for some seconds new ones can't start. Copy the `callsign-standby.tar` it makes to the CallSign folder on the standby, in a safe way (`scp`). **It holds the server's secrets.** On the standby:

```bash
./standby.sh join callsign-standby.tar
```

This replaces what that server had; a database it had is kept in a Docker volume named `callsign_database_before_…`. Delete the file on both servers, and set `FREESWITCH_PUBLIC_IP` in the standby's `.env` to its own public address if it is behind NAT.

**System → Servers** on the working server then shows the standby, whether its database is up to date, and when the files were last copied. Look there now and then: a standby that has stopped copying is no standby.

## Being told

System admins with an email address get an email when something is wrong for more than 5 minutes, and another when it has been over for 5:

- **From the working server:** the standby is silent, its database doesn't follow or is far behind, or files can't be copied.
- **From the standby:** the working server doesn't answer. The email says how to take over, and when not to.

This needs an email server under **System → Global Settings**, or `SMTP_HOST` in `.env`, that both servers can reach: a mail server that runs on the working server is gone with it. The Servers page says when nobody would be told. If both servers are gone, or the internet connection they share, no email can be sent: have something outside watch the site too.

## Take over

When the working server is lost, on the standby:

```bash
./standby.sh takeover
```

It says how old its copy is, and asks before it goes on. It takes under half a minute. Then make everything find it:

1. **The website and phones:** point the DNS records of the PBX's and tenants' domains at the standby. If both servers are on one network, moving the old server's address to it is quicker. Phones follow when the old record has run out and they sign in again, so keep the records' lifetime (TTL) short, 5 minutes or less.
2. **Carriers** that send calls to an address: give them the standby's. Best is to have both on file from the start. Trunks that sign in do so from the standby by themselves.
3. **The website's certificate** is requested again once the domain points there; until then browsers and TLS phones refuse the connection.

If the old server still works and you can't stop it, `./standby.sh takeover --force` takes over anyway. The old one stops as soon as it hears of it, and signs out of the trunks.

## The old server

When it comes back and can reach the new one, it waits, and the Servers page says its database is out of date. **Don't start it where it can't reach the other one**: it can't know it was replaced, and would work with old data until it can. Whatever only it had stays in its old database.

To make it the standby of the new one, do the same again the other way round: `allow` on the server that works now, `join` on the old one.

## Move back, or change servers on purpose

With both in order, stop the working server first and nothing is lost:

```bash
docker compose stop
```

then take over on the standby and point the domains there.

## Stop having one

On the working server:

```bash
./standby.sh remove
```

Do this when a standby is gone for good. While it is away, the working server keeps up to 10 GB of changes for it. After that the standby can't catch up, and the Servers page says to set it up again.

Before you use the old standby for something else, delete its data: it has everything the working server had.
