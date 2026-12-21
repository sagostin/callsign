#!/bin/bash
# CallSign Fail2Ban Installation Script
# Run as root on the FreeSWITCH server

set -e

echo "=== Installing Fail2Ban for CallSign ==="

# Install fail2ban if not present
if ! command -v fail2ban-client &> /dev/null; then
    echo "Installing fail2ban..."
    apt-get update
    apt-get install -y fail2ban
fi

# Copy filter
SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cp "$SCRIPT_DIR/etc/fail2ban/filter.d/freeswitch-callsign.conf" /etc/fail2ban/filter.d/

# Copy jail config
cp "$SCRIPT_DIR/etc/fail2ban/jail.d/freeswitch-callsign.conf" /etc/fail2ban/jail.d/

# Copy action and report script
cp "$SCRIPT_DIR/etc/fail2ban/action.d/callsign-report.conf" /etc/fail2ban/action.d/
mkdir -p /opt/callsign/fail2ban
cp "$SCRIPT_DIR/etc/fail2ban/action.d/callsign-report.sh" /opt/callsign/fail2ban/
chmod +x /opt/callsign/fail2ban/callsign-report.sh

# Settings for the report script: the API's INTERNAL_API_KEY, taken from the
# CallSign .env (or CALLSIGN_ENV_FILE) when present
ENV_SRC="${CALLSIGN_ENV_FILE:-$SCRIPT_DIR/../../.env}"
if [ ! -f /opt/callsign/fail2ban/callsign-report.env ]; then
    KEY=""
    PORT=""
    if [ -f "$ENV_SRC" ]; then
        KEY="$(grep -E '^INTERNAL_API_KEY=' "$ENV_SRC" | head -1 | cut -d= -f2-)"
        PORT="$(grep -E '^API_PORT=' "$ENV_SRC" | head -1 | cut -d= -f2-)"
    fi
    (
        umask 077
        printf 'CALLSIGN_API_URL=http://127.0.0.1:%s/api\nCALLSIGN_INTERNAL_KEY=%s\n' \
            "${PORT:-8080}" "$KEY" > /opt/callsign/fail2ban/callsign-report.env
    )
    if [ -z "$KEY" ]; then
        echo "WARNING: INTERNAL_API_KEY not found; set CALLSIGN_INTERNAL_KEY in /opt/callsign/fail2ban/callsign-report.env"
    fi
fi

# Disable default sshd jail if no SSH log exists
if [ ! -f /var/log/auth.log ] && [ ! -f /var/log/secure ]; then
    echo "Disabling default sshd jail (no SSH logs found)..."
    cat > /etc/fail2ban/jail.d/00-disable-defaults.conf << 'EOF'
[sshd]
enabled = false

[sshd-ddos]
enabled = false
EOF
fi

# Enable fail2ban
systemctl enable fail2ban
systemctl restart fail2ban

echo "=== Fail2Ban installed and configured ==="
echo ""
echo "Testing filter against freeswitch.log..."
fail2ban-regex /var/log/freeswitch/freeswitch.log /etc/fail2ban/filter.d/freeswitch-callsign.conf --print-all-matched 2>/dev/null || echo "Log test skipped (file may not exist)"
echo ""
echo "Current status:"
fail2ban-client status 2>/dev/null || echo "Checking status..."
fail2ban-client status freeswitch-callsign 2>/dev/null || echo "Jail will be active after FreeSWITCH log is created"

echo ""
echo "=== Setup Complete ==="
echo "Ban settings: 3 failures in 5 mins = 1 hour ban"
echo "Check status: fail2ban-client status freeswitch-callsign"
echo "Unban IP:     fail2ban-client set freeswitch-callsign unbanip <IP>"
