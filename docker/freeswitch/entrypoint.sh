#!/bin/sh
# Seeds /etc/freeswitch on first start and renders the two files that carry
# deployment settings (event_socket, xml_curl) on every start, so changing
# .env and restarting the container is enough.
set -eu

CONF=/etc/freeswitch
VANILLA=/usr/share/freeswitch/conf/vanilla
CALLSIGN=/usr/share/callsign/freeswitch-conf

: "${FREESWITCH_ESL_PASSWORD:=ClueCon}"
: "${FREESWITCH_ESL_LISTEN_IP:=127.0.0.1}"
: "${FREESWITCH_ESL_PORT:=8021}"
: "${FREESWITCH_XML_CURL_URL:=http://127.0.0.1:${API_PORT:-8080}/api/freeswitch}"
: "${FREESWITCH_API_KEY:=}"
# Seconds to wait for the CallSign API before starting FreeSWITCH (0 = don't)
: "${FREESWITCH_WAIT_FOR_API:=180}"

xml_escape() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' -e 's/"/\&quot;/g'; }

if [ ! -f "$CONF/freeswitch.xml" ]; then
    echo "callsign-freeswitch: seeding $CONF"
    mkdir -p "$CONF"
    # Vanilla gives lang/ phrases, tls/ and the stock autoload_configs;
    # CallSign's files replace freeswitch.xml, vars.xml and the configs it owns.
    if [ -d "$VANILLA" ]; then
        # The API serves (xml_curl) or writes the folders left out here, and
        # wrote its SIP profiles before this ran: leave what's in them. They
        # exist even if empty: stock autoload configs still include them.
        ours="dialplan directory sip_profiles chatplan jingle_profiles skinny_profiles mrcp_profiles ivr_menus"
        for d in $ours; do mkdir -p "$CONF/$d"; done
        for f in "$VANILLA"/*; do
            case " $ours " in
                *" $(basename "$f") "*) ;;
                *) cp -a "$f" "$CONF/" ;;
            esac
        done
        # Vanilla module list loads modules this image does not ship
        rm -f "$CONF/autoload_configs/modules.conf.xml"
    fi
    cp -a "$CALLSIGN/." "$CONF/"
    # freeswitch.xml includes languages/<lang>/*.xml; vanilla ships lang/<lang>
    if [ -d "$CONF/lang" ] && [ ! -e "$CONF/languages" ]; then
        ln -s lang "$CONF/languages"
    fi
    # ...and only some languages: give the rest an empty folder so the
    # include does not log an error
    for l in $(sed -n 's|.*data="languages/\([a-z]*\)/\*\.xml".*|\1|p' "$CONF/freeswitch.xml"); do
        mkdir -p "$CONF/lang/$l"
    done
fi
# Seed stock prompts and music into a fresh (host-mounted) sounds dir
SOUNDS=/usr/share/freeswitch/sounds
if [ -d /usr/share/callsign/sounds ]; then
    for d in /usr/share/callsign/sounds/*; do
        name=$(basename "$d")
        if [ ! -e "$SOUNDS/$name" ]; then
            echo "callsign-freeswitch: seeding $SOUNDS/$name"
            cp -a "$d" "$SOUNDS/"
        fi
    done
    # Languages the image has gained since: any voice not there yet
    for d in /usr/share/callsign/sounds/*/*/*/; do
        name=${d#/usr/share/callsign/sounds/}
        case "$name" in music/*) continue ;; esac
        if [ -d "$d" ] && [ ! -e "$SOUNDS/$name" ]; then
            echo "callsign-freeswitch: seeding $SOUNDS/$name"
            mkdir -p "$SOUNDS/$(dirname "$name")" && cp -a "$d" "$SOUNDS/$(dirname "$name")/"
        fi
    done
fi
# Installs seeded before the image had mod_ws_bridge don't load it yet
MODS="$CONF/autoload_configs/modules.conf.xml"
if [ -f /usr/lib/freeswitch/mod/mod_ws_bridge.so ] && [ -f "$MODS" ] && ! grep -q 'mod_ws_bridge' "$MODS"; then
    echo "callsign-freeswitch: adding mod_ws_bridge to $MODS"
    sed -i 's#</modules>#    <load module="mod_ws_bridge"/>\n  </modules>#' "$MODS"
fi
# ...nor the modules that say numbers in other languages
if [ -f "$MODS" ]; then
    for so in /usr/lib/freeswitch/mod/mod_say_*.so; do
        m=$(basename "$so" .so)
        if [ -f "$so" ] && ! grep -q "\"$m\"" "$MODS"; then
            echo "callsign-freeswitch: adding $m to $MODS"
            sed -i "s#</modules>#    <load module=\"$m\"/>\n  </modules>#" "$MODS"
        fi
    done
fi
# FreeSWITCH says numbers only in languages with an entry of their own, and
# vanilla has one for a few. Add the rest, to installs seeded earlier too.
if [ -f "$CONF/freeswitch.xml" ] && [ -d "$CONF/languages" ]; then
    if ! grep -q 'languages/callsign/' "$CONF/freeswitch.xml"; then
        echo "callsign-freeswitch: including languages/callsign in $CONF/freeswitch.xml"
        sed -i 's#\(<section name="languages"[^>]*>\)#\1\n    <X-PRE-PROCESS cmd="include" data="languages/callsign/*.xml"/>#' "$CONF/freeswitch.xml"
    fi
    mkdir -p "$CONF/languages/callsign"
    {
        echo '<!-- Rendered by callsign-freeswitch at container start -->'
        echo '<include>'
        for so in /usr/lib/freeswitch/mod/mod_say_*.so; do
            l=$(basename "$so" .so); l=${l#mod_say_}
            if grep -q "languages/$l/" "$CONF/freeswitch.xml" && grep -qs "<language name=\"$l\"" "$CONF/languages/$l"/*.xml; then
                continue
            fi
            echo "  <language name=\"$l\" say-module=\"$l\"><phrases><macros/></phrases></language>"
        done
        echo '</include>'
    } > "$CONF/languages/callsign/say.xml"
fi
mkdir -p "$CONF/sip_profiles" "$CONF/chatplan" /var/lib/freeswitch/storage /var/lib/freeswitch/recordings /var/log/freeswitch

cat > "$CONF/autoload_configs/event_socket.conf.xml" <<XML
<!-- Rendered by callsign-freeswitch at container start; edit .env instead -->
<configuration name="event_socket.conf" description="Socket Client">
  <settings>
    <param name="nat-map" value="false"/>
    <param name="listen-ip" value="$(xml_escape "$FREESWITCH_ESL_LISTEN_IP")"/>
    <param name="listen-port" value="$(xml_escape "$FREESWITCH_ESL_PORT")"/>
    <param name="password" value="$(xml_escape "$FREESWITCH_ESL_PASSWORD")"/>
    <param name="apply-inbound-acl" value="loopback.auto"/>
  </settings>
</configuration>
XML
# A non-loopback listener needs its own ACL; let the admin decide which.
if [ "$FREESWITCH_ESL_LISTEN_IP" != "127.0.0.1" ] && [ "$FREESWITCH_ESL_LISTEN_IP" != "::1" ]; then
    sed -i '/apply-inbound-acl/d' "$CONF/autoload_configs/event_socket.conf.xml"
    echo "callsign-freeswitch: WARNING ESL listens on $FREESWITCH_ESL_LISTEN_IP without an inbound ACL" >&2
fi

# The address callers and phones reach, when the server's own is private.
# Unset, whatever vars.xml says stays.
if [ -n "${FREESWITCH_PUBLIC_IP:-}" ]; then
    case "$FREESWITCH_PUBLIC_IP" in
        *[!0-9a-fA-F.:]*) echo "callsign-freeswitch: WARNING FREESWITCH_PUBLIC_IP isn't an IP address; ignored" >&2 ;;
        *) sed -i -E "s#(data=\"external_(rtp|sip)_ip=)[^\"]*\"#\1$FREESWITCH_PUBLIC_IP\"#" "$CONF/vars.xml" ;;
    esac
fi

creds=""
if [ -n "$FREESWITCH_API_KEY" ]; then
    creds="
      <param name=\"gateway-credentials\" value=\"freeswitch:$(xml_escape "$FREESWITCH_API_KEY")\"/>
      <param name=\"auth-scheme\" value=\"basic\"/>"
fi
base=$(xml_escape "${FREESWITCH_XML_CURL_URL%/}")
{
    echo '<!-- Rendered by callsign-freeswitch at container start; edit .env instead -->'
    echo '<configuration name="xml_curl.conf" description="cURL XML Gateway">'
    echo '  <bindings>'
    for section in directory dialplan configuration; do
        cat <<XML
    <binding name="$section">
      <param name="gateway-url" value="$base/$section" bindings="$section"/>
      <param name="method" value="POST"/>
      <param name="timeout" value="10"/>$creds
    </binding>
XML
    done
    echo '  </bindings>'
    echo '</configuration>'
} > "$CONF/autoload_configs/xml_curl.conf.xml"

# FreeSWITCH reads most module configs (callcenter, conference, ivr, acl...)
# over xml_curl once, when each module loads, and the API writes the SIP
# profile files at its own startup. Starting before the API is up leaves
# those modules unconfigured and no SIP profiles, so wait for it.
if [ "$FREESWITCH_WAIT_FOR_API" -gt 0 ] 2>/dev/null; then
    health="${FREESWITCH_XML_CURL_URL%/}"
    health="${health%/freeswitch}/health"
    waited=0
    until curl -fs -o /dev/null --max-time 3 "$health"; do
        # A standby: its phones come when it takes over, however long that is
        if curl -s --max-time 3 "$health" | grep -q '"status":"standby"'; then
            [ "$waited" -ge 0 ] && echo "callsign-freeswitch: this server is a standby; starting when it takes over"
            waited=-1; sleep 2; continue
        fi
        [ "$waited" -lt 0 ] && waited=0
        if [ "$waited" -ge "$FREESWITCH_WAIT_FOR_API" ]; then
            echo "callsign-freeswitch: WARNING API not ready at $health after ${waited}s; starting anyway" >&2
            break
        fi
        [ "$waited" -eq 0 ] && echo "callsign-freeswitch: waiting for CallSign API at $health"
        sleep 2; waited=$((waited + 2))
    done
fi

exec "$@"
