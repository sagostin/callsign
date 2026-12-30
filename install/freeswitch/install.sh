#!/bin/bash

# ============================================================================
# CallSign - FreeSWITCH Installation Script
# ============================================================================
# Installs FreeSWITCH and configures it for CallSign PBX
# Supports Debian/Ubuntu systems
# ============================================================================

set -e

# Colors
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
NC='\033[0m'

log_info() { echo -e "${BLUE}[INFO]${NC} $1"; }
log_success() { echo -e "${GREEN}[✓]${NC} $1"; }
log_warning() { echo -e "${YELLOW}[WARNING]${NC} $1"; }
log_error() { echo -e "${RED}[ERROR]${NC} $1"; }

# ============================================================================
# Check Prerequisites
# ============================================================================

if [ "$EUID" -ne 0 ]; then
    log_error "This script must be run as root"
    exit 1
fi

if [ ! -f /etc/os-release ]; then
    log_error "Cannot detect OS version"
    exit 1
fi

. /etc/os-release
log_info "Detected OS: $ID $VERSION_ID"

# ============================================================================
# Configuration
# ============================================================================

# From the environment, else from CallSign's .env, which the API uses too.
# --configure-only sets up a FreeSWITCH that is already installed.
HERE="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="${ENV_FILE:-$HERE/../../.env}"
from_env() { [ -f "$ENV_FILE" ] && sed -n "s/^$1=//p" "$ENV_FILE" | tail -1 || true; }

CALLSIGN_API_URL="${CALLSIGN_API_URL:-http://127.0.0.1:8080}"
ESL_PASSWORD="${ESL_PASSWORD:-$(from_env FREESWITCH_ESL_PASSWORD)}"
ESL_LISTEN_IP="${ESL_LISTEN_IP:-127.0.0.1}"
ESL_PORT="${ESL_PORT:-$(from_env FREESWITCH_ESL_PORT)}"
ESL_PORT="${ESL_PORT:-8021}"
FREESWITCH_API_KEY="${FREESWITCH_API_KEY:-$(from_env FREESWITCH_API_KEY)}"
FREESWITCH_PUBLIC_IP="${FREESWITCH_PUBLIC_IP:-$(from_env FREESWITCH_PUBLIC_IP)}"

if [ -z "$FREESWITCH_API_KEY" ] || [ -z "$ESL_PASSWORD" ]; then
    log_error "FREESWITCH_API_KEY and FREESWITCH_ESL_PASSWORD aren't in $ENV_FILE: run configure.sh first"
    log_error "The API refuses FreeSWITCH without the key, so no phone could sign in"
    exit 1
fi
if [ -n "$FREESWITCH_PUBLIC_IP" ] && [[ ! "$FREESWITCH_PUBLIC_IP" =~ ^[0-9a-fA-F.:]+$ ]]; then
    log_error "FREESWITCH_PUBLIC_IP isn't an IP address"
    exit 1
fi

if [ "${1:-}" != "--configure-only" ]; then

# ============================================================================
# Install Dependencies
# ============================================================================

log_info "Installing dependencies..."

apt-get update
# Note: ntp is NOT installed — Debian 12+ uses systemd-timesyncd by default
apt-get install -y \
    wget curl gnupg2 lsb-release \
    ca-certificates apt-transport-https \
    sox libsox-fmt-all \
    sngrep

log_success "Dependencies installed"

# ============================================================================
# Install FreeSWITCH
# ============================================================================

if [ -z "$SIGNALWIRE_TOKEN" ]; then
    log_warning "No SIGNALWIRE_TOKEN set - using system packages if available"
    
    # Try system repos
    if apt-cache show freeswitch >/dev/null 2>&1; then
        log_info "Installing FreeSWITCH from system repositories..."
        apt-get install -y freeswitch freeswitch-mod-commands \
            freeswitch-mod-console freeswitch-mod-sofia \
            freeswitch-mod-event-socket
    else
        log_error "FreeSWITCH not found in repositories"
        log_info ""
        log_info "To use official SignalWire packages:"
        log_info "  1. Get token from https://freeswitch.signalwire.com/"
        log_info "  2. Run: export SIGNALWIRE_TOKEN=your_token"
        log_info "  3. Re-run this script"
        exit 1
    fi
else
    log_info "Installing from SignalWire repository..."
    
    # Add SignalWire repo
    wget --http-user=signalwire --http-password=$SIGNALWIRE_TOKEN \
        -O /usr/share/keyrings/signalwire-freeswitch-repo.gpg \
        https://freeswitch.signalwire.com/repo/deb/debian-release/signalwire-freeswitch-repo.gpg

    echo "machine freeswitch.signalwire.com login signalwire password $SIGNALWIRE_TOKEN" > /etc/apt/auth.conf
    chmod 600 /etc/apt/auth.conf

    CODENAME=$(lsb_release -sc)
    echo "deb [signed-by=/usr/share/keyrings/signalwire-freeswitch-repo.gpg] https://freeswitch.signalwire.com/repo/deb/debian-release/ $CODENAME main" > /etc/apt/sources.list.d/freeswitch.list

    apt-get update

    # Install core packages
    apt-get install -y \
        freeswitch-meta-bare freeswitch-conf-vanilla \
        freeswitch-mod-commands freeswitch-mod-console freeswitch-mod-logfile \
        freeswitch-lang-en freeswitch-mod-say-en freeswitch-sounds-en-us-callie

    # Install essential modules
    apt-get install -y \
        freeswitch-mod-event-socket freeswitch-mod-sofia freeswitch-mod-loopback \
        freeswitch-mod-conference freeswitch-mod-db freeswitch-mod-dptools \
        freeswitch-mod-expr freeswitch-mod-fifo freeswitch-mod-hash \
        freeswitch-mod-httapi freeswitch-mod-valet-parking freeswitch-mod-dialplan-xml \
        freeswitch-mod-sndfile freeswitch-mod-native-file freeswitch-mod-local-stream \
        freeswitch-mod-tone-stream freeswitch-mod-lua freeswitch-meta-mod-say \
        freeswitch-mod-xml-curl freeswitch-mod-xml-cdr freeswitch-mod-json-cdr \
        freeswitch-mod-verto freeswitch-mod-rtc freeswitch-mod-callcenter \
        freeswitch-mod-voicemail freeswitch-mod-directory \
        freeswitch-mod-flite freeswitch-mod-tts-commandline \
        freeswitch-mod-spandsp freeswitch-mod-sms freeswitch-mod-shout \
        freeswitch-mod-esf freeswitch-mod-enum freeswitch-mod-opus \
        freeswitch-meta-codecs freeswitch-mod-pgsql \
        freeswitch-music-default
fi

log_success "FreeSWITCH installed"

fi # not --configure-only

# ============================================================================
# Configure FreeSWITCH for CallSign
# ============================================================================

log_info "Configuring FreeSWITCH..."

# Keep what was there
BACKUP="/etc/freeswitch.before-callsign-$(date +%Y%m%d-%H%M%S)"
cp -a /etc/freeswitch "$BACKUP"
log_info "The settings so far are in $BACKUP"

# CallSign's own files. The dialplan, directory and SIP profiles come from
# the API, so the demo ones go.
for d in dialplan directory sip_profiles chatplan; do
    rm -rf "/etc/freeswitch/${d:?}"
    mkdir -p "/etc/freeswitch/$d"
done
cp -a "$HERE/etc/freeswitch/." /etc/freeswitch/
if [ -d /etc/freeswitch/lang ] && [ ! -e /etc/freeswitch/languages ]; then
    ln -s lang /etc/freeswitch/languages
fi
for l in $(sed -n 's|.*data="languages/\([a-z]*\)/\*\.xml".*|\1|p' /etc/freeswitch/freeswitch.xml); do
    mkdir -p "/etc/freeswitch/languages/$l"
done
if [ -n "$FREESWITCH_PUBLIC_IP" ]; then
    sed -i -E "s#(data=\"external_(rtp|sip)_ip=)[^\"]*\"#\1$FREESWITCH_PUBLIC_IP\"#" /etc/freeswitch/vars.xml
fi

xml_escape() { printf '%s' "$1" | sed -e 's/&/\&amp;/g' -e 's/</\&lt;/g' -e 's/>/\&gt;/g' -e 's/"/\&quot;/g'; }

# Configure Event Socket
cat > /etc/freeswitch/autoload_configs/event_socket.conf.xml << EOF
<configuration name="event_socket.conf" description="Socket Client">
  <settings>
    <param name="nat-map" value="false"/>
    <param name="listen-ip" value="$ESL_LISTEN_IP"/>
    <param name="listen-port" value="$ESL_PORT"/>
    <param name="password" value="$(xml_escape "$ESL_PASSWORD")"/>
  </settings>
</configuration>
EOF

# Configure XML CURL for CallSign API
{
    echo '<configuration name="xml_curl.conf" description="cURL XML Gateway">'
    echo '  <bindings>'
    for section in directory dialplan configuration; do
        cat << EOF
    <binding name="$section">
      <param name="gateway-url" value="$CALLSIGN_API_URL/api/freeswitch/$section" bindings="$section"/>
      <param name="gateway-credentials" value="freeswitch:$(xml_escape "$FREESWITCH_API_KEY")"/>
      <param name="auth-scheme" value="basic"/>
      <param name="method" value="POST"/>
      <param name="timeout" value="10"/>
    </binding>
EOF
    done
    echo '  </bindings>'
    echo '</configuration>'
} > /etc/freeswitch/autoload_configs/xml_curl.conf.xml

# Set permissions
chown -R freeswitch:freeswitch /etc/freeswitch
chmod -R 755 /etc/freeswitch
# These hold passwords and keys. The API runs as root, so it can still write here.
chmod 640 /etc/freeswitch/autoload_configs/{event_socket,xml_curl}.conf.xml
find /etc/freeswitch/tls -name '*.pem' -exec chmod 600 {} + 2>/dev/null || true

# Create storage directories
mkdir -p /var/lib/freeswitch/{recordings,voicemail,fax}
chown -R freeswitch:freeswitch /var/lib/freeswitch

log_success "FreeSWITCH configured"

# ============================================================================
# Start FreeSWITCH
# ============================================================================

log_info "Starting FreeSWITCH..."

# It gets its settings from the API as it starts, so it waits for it: after a
# reboot Docker may take longer. Three minutes at most.
mkdir -p /etc/systemd/system/freeswitch.service.d
cat > /etc/systemd/system/freeswitch.service.d/callsign.conf << EOF
[Service]
TimeoutStartSec=300
ExecStartPre=-/bin/sh -c 'n=0; until curl -fs -o /dev/null --max-time 3 $CALLSIGN_API_URL/api/health || [ \$\$n -ge 60 ]; do n=\$\$((n+1)); sleep 3; done'
EOF
systemctl daemon-reload
systemctl enable freeswitch

if ! curl -fs -o /dev/null --max-time 3 "$CALLSIGN_API_URL/api/health"; then
    systemctl stop freeswitch || true
    log_success "FreeSWITCH is set up"
    log_info "CallSign isn't running yet. Start it, then: sudo systemctl start freeswitch"
    exit 0
fi

systemctl restart freeswitch
sleep 3

if systemctl is-active --quiet freeswitch; then
    log_success "FreeSWITCH is running"
else
    log_error "FreeSWITCH failed to start"
    log_info "Check logs: journalctl -u freeswitch"
    exit 1
fi

# ============================================================================
# Summary
# ============================================================================

echo ""
echo -e "${GREEN}============================================${NC}"
echo -e "${GREEN}FreeSWITCH Installation Complete!${NC}"
echo -e "${GREEN}============================================${NC}"
echo ""
echo "Configuration:"
echo "  ESL Port: $ESL_PORT"
echo "  API URL: $CALLSIGN_API_URL"
echo ""
echo "Useful commands:"
echo "  fs_cli              - FreeSWITCH CLI"
echo "  fs_cli -x 'status'  - Check status"
echo "  journalctl -u freeswitch -f  - View logs"
echo ""
