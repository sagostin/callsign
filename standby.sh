#!/usr/bin/env bash
# Sets up a standby server: a second CallSign server with a copy of this one's
# database and files, that an admin can tell to take over.
# See docs/guides/STANDBY.md.
set -euo pipefail
cd "$(dirname "${BASH_SOURCE[0]}")"

BUNDLE=callsign-standby.tar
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

allow() {
    [ $# -eq 2 ] || { usage; exit 2; }
    address "$1"; address "$2"
    [ -f .env ] || die "there is no .env here"
    [ "$(printf 'SELECT pg_is_in_recovery();' | sql)" = f ] || die "this server is a standby itself"
    local range="$1/32"
    case "$1" in
        *:*) range="$1/128" ;;
        *[!0-9.]*) range="$1" ;; # a name
    esac
    say "The API starts again at the end. Calls in progress go on; for some seconds new ones can't start."
    confirm ALLOW "$1 will be able to copy the whole database."

    local tmp password
    tmp=$(mktemp -d)
    # shellcheck disable=SC2064
    trap "rm -rf '$tmp'" EXIT
    umask 077
    password=$(openssl rand -hex 32)

    # Encrypts the copy on its way. The standby knows this server by the
    # password both have, not by the certificate's name.
    if [ "$(printf 'SHOW ssl;' | sql)" = off ]; then
        openssl req -x509 -newkey rsa:2048 -nodes -days 36500 -subj /CN=callsign-database \
            -keyout "$tmp/key.pem" -out "$tmp/cert.pem" 2>/dev/null
        local f
        for f in key cert; do
            compose exec -T -u postgres postgres sh -c "umask 077; cat > \"\$PGDATA/callsign-$f.pem\"" < "$tmp/$f.pem"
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

remove() {
    [ $# -eq 0 ] || { usage; exit 2; }
    confirm REMOVE "The standby can't follow this server any more."
    sql <<SQL
SELECT pg_terminate_backend(active_pid) IS NULL FROM pg_replication_slots WHERE slot_name = '$ROLE' AND active \g /dev/null
SELECT pg_sleep(1) FROM pg_replication_slots WHERE slot_name = '$ROLE' \g /dev/null
SELECT pg_drop_replication_slot('$ROLE') IS NULL FROM pg_replication_slots WHERE slot_name = '$ROLE' \g /dev/null
DROP ROLE IF EXISTS $ROLE;
SQL
    compose exec -T -u postgres postgres sh -c "sed -i '/ $ROLE /d' \"\$PGDATA/pg_hba.conf\""
    printf 'SELECT pg_reload_conf() IS NULL \\g /dev/null\n' | sql
    put PEER_ADDRESS "" .env
    compose up -d --no-deps api
    say "Done. Take the standby off the list on System > Servers once it is stopped."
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

    local old there
    old="callsign_database_before_$(date +%Y%m%d%H%M%S)"
    there=$(compose run --rm --no-deps -T --entrypoint sh postgres -c 'if [ -s "$PGDATA/PG_VERSION" ]; then echo yes; else echo no; fi' </dev/null) \
        || die "PostgreSQL's container doesn't start here"
    case "$there" in *yes*|*no*) ;; *) die "can't tell whether there is a database here already" ;; esac
    if [ "${there%yes*}" != "$there" ]; then
        say "Keeping the old database in the volume $old"
        docker volume create "$old" >/dev/null
        compose run --rm --no-deps -T -v "$old:/old" --entrypoint sh postgres -c 'cp -a "$PGDATA/." /old/' </dev/null
    fi
    say "Copying the database from $theirs. This can take a while."
    printf '%s\n' "$password" | compose run --rm --no-deps -T --entrypoint sh postgres -c "
        read -r PGPASSWORD; export PGPASSWORD
        find \"\$PGDATA\" -mindepth 1 -delete
        chown postgres \"\$PGDATA\" && chmod 700 \"\$PGDATA\"
        exec su postgres -s /bin/sh -c 'exec pg_basebackup -D \"\$PGDATA\" -R -X stream -S $ROLE -c fast -d \"host=$main port=5432 user=$ROLE application_name=$mine sslmode=require channel_binding=require connect_timeout=10\"'" \
        || die "the database couldn't be copied. Check that this server reaches port 5432 of $main, then run this again"
    compose up -d
    say ""
    say "Done: this server waits, and follows $theirs. System > Servers there shows it within a minute."
    say "Delete $1 here and on $theirs."
}

case "${1:-}" in
    allow|join|remove) "$@" ;;
    takeover) shift; compose exec api ./callsign-api takeover "$@" ;;
    *) usage; [ $# -eq 0 ] || exit 2 ;;
esac
