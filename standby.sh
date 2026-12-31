#!/usr/bin/env bash
# Sets up a standby server: a second CallSign server with a copy of this one's
# database and files, that an admin can tell to take over.
# See docs/guides/STANDBY.md.
# The …-database commands do so for only the database that several servers
# share. See docs/guides/SHARED_LOAD.md.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

BUNDLE=callsign-standby.tar
DATABASE_BUNDLE=callsign-database.tar
ROLE=callsign_standby # the database user, and its place in the log
KEEP=10GB             # changes kept for a standby that is away

usage() {
    cat <<'USAGE'
On the server that works:
  ./standby.sh allow <standby's address> <this server's address>
      Lets the standby copy the database, and writes callsign-standby.tar
      for it. The file holds this server's secrets.
  ./standby.sh remove
      Stops expecting a standby.

On the standby:
  ./standby.sh join callsign-standby.tar
      Copies the database and starts this server, waiting.
  ./standby.sh takeover [--force]
      Makes this the server that works.

For servers that share the load, a copy of only their database:
  ./standby.sh allow-database <copy's address> <this server's address>
      On the server with the database. Writes callsign-database.tar.
  ./standby.sh join-database callsign-database.tar
      On the server for the copy: makes it.
  ./standby.sh takeover-database [--force]
      On any of them: makes the copy the main database, for all servers.
  ./standby.sh remove-database
      On the server with the database: stops expecting a copy.
USAGE
}

say() { printf '%s\n' "$*"; }
die() { printf 'Stopped: %s\n' "$*" >&2; exit 1; }

compose() { docker compose "$@"; }

# setting NAME [FILE]: its value in .env
setting() { sed -n "s/^$1=//p" "${2:-.env}" | tail -1 | sed -e 's/^"\(.*\)"$/\1/' -e "s/^'\(.*\)'\$/\1/"; }

# put NAME VALUE FILE: set it, wherever it is
put() {
    local tmp
    tmp=$(mktemp "$3.XXXXXX")
    grep -v "^$1=" "$3" > "$tmp" || true
    printf '%s=%s\n' "$1" "$2" >> "$tmp"
    chmod 600 "$tmp"
    mv "$tmp" "$3"
}

address() { # only what an address can have, as it goes in settings and SQL
    case "$1" in ''|*[!0-9A-Za-z.:-]*) die "\"$1\" isn't an address" ;; esac
}

server_name() {
    local n
    n=$(setting SERVER_NAME "${1:-.env}")
    printf '%s' "${n:-$(hostname)}"
}

sql() { # reads the statements, so passwords aren't in a command line
    compose exec -T postgres sh -c 'exec psql -q -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -At'
}

confirm() { # WORD QUESTION
    local typed
    printf '%s Type %s to go on: ' "$2" "$1"
    read -r typed || true
    [ "$typed" = "$1" ] || die "nothing was changed"
}

# let_copy ADDRESS TMP: lets a server there copy the database, with $password
let_copy() {
    local f range="$1/32"
    case "$1" in
        *:*) range="$1/128" ;;
        *[!0-9.]*) range="$1" ;; # a name
    esac
    password=$(openssl rand -hex 32)

    # Encrypts the copy on its way. The standby knows this server by the
    # password both have, not by the certificate's name.
    if [ "$(printf 'SHOW ssl;' | sql)" = off ]; then
        openssl req -x509 -newkey rsa:2048 -nodes -days 36500 -subj /CN=callsign-database \
            -keyout "$2/key.pem" -out "$2/cert.pem" 2>/dev/null
        for f in key cert; do
            compose exec -T -u postgres postgres sh -c "umask 077; cat > \"\$PGDATA/callsign-$f.pem\"" < "$2/$f.pem"
        done
        sql <<'SQL'
ALTER SYSTEM SET ssl_cert_file = 'callsign-cert.pem';
ALTER SYSTEM SET ssl_key_file = 'callsign-key.pem';
ALTER SYSTEM SET ssl = on;
SQL
    fi

    sql <<SQL
SET password_encryption = 'scram-sha-256';
DO \$\$ BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '$ROLE') THEN
    CREATE ROLE $ROLE;
  END IF;
END \$\$;
ALTER ROLE $ROLE WITH LOGIN REPLICATION PASSWORD '$password';
SELECT pg_terminate_backend(active_pid) IS NULL FROM pg_replication_slots WHERE slot_name = '$ROLE' AND active \g /dev/null
SELECT pg_sleep(1) FROM pg_replication_slots WHERE slot_name = '$ROLE' \g /dev/null
SELECT pg_drop_replication_slot('$ROLE') IS NULL FROM pg_replication_slots WHERE slot_name = '$ROLE' \g /dev/null
SELECT pg_create_physical_replication_slot('$ROLE', true) IS NULL \g /dev/null
SQL
    printf "ALTER SYSTEM SET max_slot_wal_keep_size = '%s';\n" "$KEEP" | sql
    compose exec -T -u postgres postgres sh -c "
        sed -i '/ $ROLE /d' \"\$PGDATA/pg_hba.conf\"
        echo 'hostssl replication $ROLE $range scram-sha-256' >> \"\$PGDATA/pg_hba.conf\""
    printf 'SELECT pg_reload_conf() IS NULL \\g /dev/null\n' | sql
}

allow() {
    [ $# -eq 2 ] || { usage; exit 2; }
    address "$1"; address "$2"
    [ -f .env ] || die "there is no .env here"
    case "$(setting POSTGRES_HOST)" in *,*) die "POSTGRES_HOST lists several databases. A server that shares the load can't have a standby; see allow-database" ;; esac
    [ "$(printf 'SELECT pg_is_in_recovery();' | sql)" = f ] || die "this server is a standby itself"
    say "The API starts again at the end. Calls in progress go on; for some seconds new ones can't start."
    confirm ALLOW "$1 will be able to copy the whole database."

    local tmp password
    tmp=$(mktemp -d)
    # shellcheck disable=SC2064
    trap "rm -rf '$tmp'" EXIT
    umask 077
    let_copy "$1" "$tmp"

    put PEER_ADDRESS "$1" .env
    mkdir "$tmp/standby"
    cp .env "$tmp/standby/env"
    put SERVER_NAME "$(server_name)" "$tmp/standby/env" # this server's, to tell them apart
    [ -f docker/caddy/Caddyfile ] && cp docker/caddy/Caddyfile "$tmp/standby/Caddyfile"
    printf 'MAIN=%s\nPASSWORD=%s\n' "$2" "$password" > "$tmp/standby/database"
    tar -cf "$BUNDLE" -C "$tmp/standby" .
    chmod 600 "$BUNDLE"

    compose up -d --no-deps api
    say ""
    say "Done. Now:"
    say "  1. Let $1 reach ports 5432 and 8090 here, and nobody else."
    say "  2. Copy $BUNDLE to the standby's CallSign folder, over a safe way: it holds this server's secrets."
    say "  3. There: ./standby.sh join $BUNDLE"
    say "  4. Delete the file on both."
}

stop_copy() {
    sql <<SQL
SELECT pg_terminate_backend(active_pid) IS NULL FROM pg_replication_slots WHERE slot_name = '$ROLE' AND active \g /dev/null
SELECT pg_sleep(1) FROM pg_replication_slots WHERE slot_name = '$ROLE' \g /dev/null
SELECT pg_drop_replication_slot('$ROLE') IS NULL FROM pg_replication_slots WHERE slot_name = '$ROLE' \g /dev/null
DROP ROLE IF EXISTS $ROLE;
SQL
    compose exec -T -u postgres postgres sh -c "sed -i '/ $ROLE /d' \"\$PGDATA/pg_hba.conf\""
    printf 'SELECT pg_reload_conf() IS NULL \\g /dev/null\n' | sql
}

remove() {
    [ $# -eq 0 ] || { usage; exit 2; }
    confirm REMOVE "The standby can't follow this server any more."
    stop_copy
    put PEER_ADDRESS "" .env
    compose up -d --no-deps api
    say "Done. Take the standby off the list on System > Servers once it is stopped."
}

# copy_database MAIN PASSWORD NAME FROM: replaces the one here, which is kept
copy_database() {
    local old there main=$1 password=$2 mine=$3
    old="callsign_database_before_$(date +%Y%m%d%H%M%S)"
    there=$(compose run --rm --no-deps -T --entrypoint sh postgres -c 'if [ -s "$PGDATA/PG_VERSION" ]; then echo yes; else echo no; fi' </dev/null) \
        || die "PostgreSQL's container doesn't start here"
    case "$there" in *yes*|*no*) ;; *) die "can't tell whether there is a database here already" ;; esac
    if [ "${there%yes*}" != "$there" ]; then
        say "Keeping the old database in the volume $old"
        docker volume create "$old" >/dev/null
        compose run --rm --no-deps -T -v "$old:/old" --entrypoint sh postgres -c 'cp -a "$PGDATA/." /old/' </dev/null
    fi
    say "Copying the database from $4. This can take a while."
    printf '%s\n' "$password" | compose run --rm --no-deps -T --entrypoint sh postgres -c "
        read -r PGPASSWORD; export PGPASSWORD
        find \"\$PGDATA\" -mindepth 1 -delete
        chown postgres \"\$PGDATA\" && chmod 700 \"\$PGDATA\"
        exec su postgres -s /bin/sh -c 'exec pg_basebackup -D \"\$PGDATA\" -R -X stream -S $ROLE -c fast -d \"host=$main port=5432 user=$ROLE application_name=$mine sslmode=require channel_binding=require connect_timeout=10\"'" \
        || die "the database couldn't be copied. Check that this server reaches port 5432 of $main, then run this again"
}

join() {
    [ $# -eq 1 ] || { usage; exit 2; }
    [ -f "$1" ] || die "there is no $1"
    local tmp main password mine theirs name
    tmp=$(mktemp -d)
    # shellcheck disable=SC2064
    trap "rm -rf '$tmp'" EXIT
    umask 077
    tar -xf "$1" -C "$tmp" ./env ./database
    tar -xf "$1" -C "$tmp" ./Caddyfile 2>/dev/null || true
    main=$(setting MAIN "$tmp/database")
    password=$(setting PASSWORD "$tmp/database")
    address "$main"
    [ -n "$password" ] || die "$1 isn't a file that ./standby.sh allow made"

    # The other server's settings, but for what is this server's own.
    theirs=$(setting SERVER_NAME "$tmp/env")
    if [ -f .env ]; then mine=$(server_name); else mine=$(hostname); fi
    case "$mine" in *[!0-9A-Za-z._-]*) die "set SERVER_NAME in .env to letters, digits, dots and dashes" ;; esac
    [ "$mine" != "$theirs" ] || die "both servers are called $mine. Put another SERVER_NAME in .env here"
    for name in FREESWITCH_PUBLIC_IP COMPOSE_PROFILES COMPOSE_FILE COMPOSE_PROJECT_NAME; do
        if [ -f .env ] && grep -q "^$name=" .env; then
            put "$name" "$(setting "$name")" "$tmp/env"
        elif [ "$name" = FREESWITCH_PUBLIC_IP ]; then
            [ -z "$(setting "$name" "$tmp/env")" ] || say "Note: set FREESWITCH_PUBLIC_IP in .env to this server's own public address, then run: docker compose up -d"
            put "$name" "" "$tmp/env"
        fi
    done
    put SERVER_NAME "$mine" "$tmp/env"
    put PEER_ADDRESS "$main" "$tmp/env"

    # What is here goes. A database is kept, in a volume of its own.
    say "This server becomes a standby of $theirs: everything runs with that server's settings and data."
    confirm JOIN "What this server has now is replaced; its database, if any, is kept in a volume of its own."
    if [ -f .env ]; then cp .env ".env.before-standby"; fi
    mv "$tmp/env" .env
    [ -f "$tmp/Caddyfile" ] && cat "$tmp/Caddyfile" > docker/caddy/Caddyfile
    compose --profile '*' stop

    copy_database "$main" "$password" "$mine" "$theirs"
    compose up -d
    say ""
    say "Done: this server waits, and follows $theirs. System > Servers there shows it within a minute."
    say "Delete $1 here and on $theirs."
}

allow_database() {
    [ $# -eq 2 ] || { usage; exit 2; }
    address "$1"; address "$2"
    [ -f .env ] || die "there is no .env here"
    [ -n "$(setting SERVER_ADDRESS)" ] || die "this server works alone (SERVER_ADDRESS is empty). Use ./standby.sh allow, for a standby with everything"
    [ "$1" != "$2" ] || die "the copy needs another server"
    [ "$(printf 'SELECT pg_is_in_recovery();' | sql)" = f ] || die "the database here is a copy itself"
    say "The API here starts again at the end. Calls in progress go on; for some seconds new ones can't start."
    confirm ALLOW "$1 will be able to copy the whole database."

    local tmp password hosts
    tmp=$(mktemp -d)
    # shellcheck disable=SC2064
    trap "rm -rf '$tmp'" EXIT
    umask 077
    let_copy "$1" "$tmp"

    hosts="$2,$1"
    mkdir "$tmp/copy"
    printf 'MAIN=%s\nPASSWORD=%s\nHOSTS=%s\nFROM=%s\n' "$2" "$password" "$hosts" "$(server_name)" > "$tmp/copy/database"
    tar -cf "$DATABASE_BUNDLE" -C "$tmp/copy" .
    chmod 600 "$DATABASE_BUNDLE"

    put POSTGRES_HOST "$hosts" .env
    compose up -d --no-deps api
    say ""
    say "Done. Now:"
    say "  1. Let the servers that share the load reach port 5432 here and on $1, and nobody else."
    say "  2. Copy $DATABASE_BUNDLE to the CallSign folder on $1, over a safe way: with it, the whole database can be copied."
    say "  3. There: ./standby.sh join-database $DATABASE_BUNDLE"
    say "  4. On every other server, set this in .env, then run: docker compose up -d api"
    say "       POSTGRES_HOST=$hosts"
    say "  5. Delete the file on both."
}

join_database() {
    [ $# -eq 1 ] || { usage; exit 2; }
    [ -f "$1" ] || die "there is no $1"
    [ -f .env ] || die "there is no .env here. Set this server up first: docs/guides/SHARED_LOAD.md"
    local tmp main password hosts from theirs ours
    tmp=$(mktemp -d)
    # shellcheck disable=SC2064
    trap "rm -rf '$tmp'" EXIT
    umask 077
    tar -xf "$1" -C "$tmp" ./database
    main=$(setting MAIN "$tmp/database")
    password=$(setting PASSWORD "$tmp/database")
    hosts=$(setting HOSTS "$tmp/database")
    from=$(setting FROM "$tmp/database")
    address "$main"
    address "${hosts#*,}"
    [ -n "$password" ] && [ "$hosts" = "$main,${hosts#*,}" ] || die "$1 isn't a file that ./standby.sh allow-database made"
    [ "$(server_name)" != "$from" ] || die "this is $from, where the main database is"
    case "$(server_name)" in *[!0-9A-Za-z._-]*) die "set SERVER_NAME in .env to letters, digits, dots and dashes" ;; esac
    [ -n "$(setting SERVER_ADDRESS)" ] || die "this server doesn't share the load: SERVER_ADDRESS is empty. Its own database would be replaced"
    case ",$(setting POSTGRES_HOST)," in
        *",$main,"*) ;;
        *) die "this server uses another database (POSTGRES_HOST in .env isn't $main). Set it up to share the load first" ;;
    esac

    # Never over the one that is in use: this can be run on the wrong server,
    # or with an old file.
    theirs=$(printf '%s\n' "$password" | compose run --rm --no-deps -T --entrypoint sh postgres -c "
        read -r PGPASSWORD; export PGPASSWORD
        exec psql -At -F ' ' -d 'host=$main port=5432 user=$ROLE replication=true sslmode=require channel_binding=require connect_timeout=10' -c IDENTIFY_SYSTEM" | cut -d ' ' -f 1,2) || true
    case "$theirs" in [0-9]*' '[0-9]*) ;; *) die "the database on $main can't be reached. Check that this server reaches its port 5432, and that the file is the latest one" ;; esac
    if [ -n "$(compose ps -q --status running postgres)" ]; then
        ours=$(printf "SELECT system_identifier, ('x' || substr(pg_walfile_name(pg_current_wal_lsn()), 1, 8))::bit(32)::bigint FROM pg_control_system() WHERE NOT pg_is_in_recovery();" | sql | tr '|' ' ') || true
        if [ "${ours% *}" = "${theirs% *}" ] && [ -n "$ours" ] && [ "${ours#* }" -ge "${theirs#* }" ]; then
            die "the database here is the main one, or as recent as the one on $main. Nothing was changed"
        fi
    fi

    say "The database on this server becomes a copy of the one on $from, which all servers use."
    confirm JOIN "What the database here has now is replaced; it is kept in a volume of its own."
    compose stop postgres
    copy_database "$main" "$password" "$(server_name)" "$from"
    put POSTGRES_HOST "$hosts" .env
    compose up -d --no-deps postgres api
    say ""
    say "Done: the database here follows the one on $from. System > Servers shows it."
    say "Delete $1 here and on $from."
}

remove_database() {
    [ $# -eq 0 ] || { usage; exit 2; }
    [ "$(printf 'SELECT pg_is_in_recovery();' | sql)" = f ] || die "the database here is a copy. Run this on the server with the main one"
    confirm REMOVE "The copy can't follow the database here any more."
    stop_copy
    say "Done. Leave only this server's address in POSTGRES_HOST, in .env on every server, and run there: docker compose up -d api"
    say "Stop the copy, or delete its data: it has the whole database."
}

case "${1:-}" in
    allow|join|remove) "$@" ;;
    takeover) shift; compose exec api ./callsign-api takeover "$@" ;;
    allow-database) shift; allow_database "$@" ;;
    join-database) shift; join_database "$@" ;;
    remove-database) shift; remove_database "$@" ;;
    # In a container of its own: the API's may be starting again and again.
    takeover-database) shift; compose run --rm --no-deps api ./callsign-api takeover-database "$@" ;;
    *) usage; [ $# -eq 0 ] || exit 2 ;;
esac
