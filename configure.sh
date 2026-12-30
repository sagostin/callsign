#!/bin/bash

# ============================================================================
# CallSign - Interactive Configuration Script
# ============================================================================
# This script helps you configure CallSign for deployment.
# It generates the .env file and starts Docker Compose.
# ============================================================================

set -e

# Colors for output
RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
BLUE='\033[0;34m'
CYAN='\033[0;36m'
NC='\033[0m' # No Color

# Script directory
SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
ENV_FILE="$SCRIPT_DIR/.env"

# ============================================================================
# Helper Functions
# ============================================================================

print_banner() {
    echo -e "${CYAN}"
    echo "  ██████╗ █████╗ ██╗     ██╗     ███████╗██╗ ██████╗ ███╗   ██╗"
    echo " ██╔════╝██╔══██╗██║     ██║     ██╔════╝██║██╔════╝ ████╗  ██║"
    echo " ██║     ███████║██║     ██║     ███████╗██║██║  ███╗██╔██╗ ██║"
    echo " ██║     ██╔══██║██║     ██║     ╚════██║██║██║   ██║██║╚██╗██║"
    echo " ╚██████╗██║  ██║███████╗███████╗███████║██║╚██████╔╝██║ ╚████║"
    echo "  ╚═════╝╚═╝  ╚═╝╚══════╝╚══════╝╚══════╝╚═╝ ╚═════╝ ╚═╝  ╚═══╝"
    echo -e "${NC}"
    echo -e "${GREEN}CallSign PBX - Setup & Configuration Script${NC}"
    echo ""
}

log_info() {
    echo -e "${BLUE}[INFO]${NC} $1"
}

log_success() {
    echo -e "${GREEN}[✓]${NC} $1"
}

log_warning() {
    echo -e "${YELLOW}[WARNING]${NC} $1"
}

log_error() {
    echo -e "${RED}[ERROR]${NC} $1"
}

prompt() {
    local message="$1"
    local default="$2"
    local var_name="$3"
    
    if [ -n "$default" ]; then
        read -p "$message [$default]: " value
        value="${value:-$default}"
    else
        read -p "$message: " value
    fi
    
    eval "$var_name='$value'"
}

prompt_password() {
    local message="$1"
    local var_name="$2"
    
    read -s -p "$message: " value
    echo ""
    eval "$var_name='$value'"
}

prompt_yes_no() {
    local message="$1"
    local default="$2"
    local var_name="$3"
    
    while true; do
        read -p "$message (y/n) [$default]: " value
        value="${value:-$default}"
        case $value in
            [Yy]* ) eval "$var_name=true"; break;;
            [Nn]* ) eval "$var_name=false"; break;;
            * ) echo "Please answer yes or no.";;
        esac
    done
}

generate_random_string() {
    openssl rand -hex "$1" 2>/dev/null || head -c "$1" /dev/urandom | od -An -v -tx1 | tr -d ' \n'
}

# ============================================================================
# Prerequisites Check
# ============================================================================

check_prerequisites() {
    log_info "Checking prerequisites..."
    
    # Check Docker is installed
    if ! command -v docker &> /dev/null; then
        log_error "Docker is not installed. Please install Docker first."
        echo "Visit: https://docs.docker.com/get-docker/"
        exit 1
    fi
    
    # Docker daemon running
    if ! docker info &> /dev/null; then
        log_error "Docker daemon is not running. Please start Docker."
        exit 1
    fi
    
    # Detect docker compose command (v2 plugin vs v1 standalone)
    if docker compose version &> /dev/null; then
        DOCKER_COMPOSE="docker compose"
    elif docker-compose version &> /dev/null; then
        DOCKER_COMPOSE="docker-compose"
    else
        log_error "Docker Compose not found. Please install Docker Compose."
        exit 1
    fi

    log_success "Docker and Docker Compose are available ($DOCKER_COMPOSE)"
}

# ============================================================================
# Configuration Collection
# ============================================================================

collect_domain_config() {
    echo ""
    echo -e "${CYAN}=== Domain Configuration ===${NC}"
    echo ""
    
    prompt "Enter your domain (use 'localhost' for local development)" "localhost" DOMAIN
    
    if [ "$DOMAIN" != "localhost" ]; then
        prompt_yes_no "Enable SSL with Let's Encrypt?" "y" SSL_ENABLED
    else
        SSL_ENABLED=false
        log_info "SSL disabled for localhost"
    fi

    prompt "Your country's two-letter code, such as US, CA, GB, DE or AU" "US" DEFAULT_COUNTRY
}

collect_database_config() {
    echo ""
    echo -e "${CYAN}=== Database Configuration ===${NC}"
    echo ""
    
    prompt "PostgreSQL username" "callsign" POSTGRES_USER
    
    log_info "Generating secure PostgreSQL password..."
    POSTGRES_PASSWORD=$(generate_random_string 16)
    log_success "Password generated"
    
    prompt "PostgreSQL database name" "callsign" POSTGRES_DB
}

collect_security_config() {
    echo ""
    echo -e "${CYAN}=== Security Configuration ===${NC}"
    echo ""
    
    log_info "Generating JWT secret..."
    JWT_SECRET=$(generate_random_string 32)
    log_success "JWT secret generated"
    
    log_info "Generating encryption key..."
    ENCRYPTION_KEY=$(generate_random_string 32)
    log_success "Encryption key generated"
    
    log_info "Generating encryption salt..."
    ENCRYPTION_SALT=$(generate_random_string 16)
    log_success "Encryption salt generated"
    
    log_info "Generating internal API key..."
    INTERNAL_API_KEY=$(generate_random_string 32)

    log_info "Generating initial admin password..."
    DEFAULT_ADMIN_PASSWORD=$(generate_random_string 12)
    log_success "Internal API key generated"
    
    log_info "Generating FreeSWITCH API key..."
    FREESWITCH_API_KEY=$(generate_random_string 16)
    log_success "FreeSWITCH API key generated"
}

collect_freeswitch_config() {
    echo ""
    echo -e "${CYAN}=== FreeSWITCH Configuration ===${NC}"
    echo ""
    
    INSTALL_FREESWITCH=false
    CONFIGURE_FREESWITCH=false
    COMPOSE_PROFILES=""
    if command -v freeswitch &> /dev/null || [ -f /usr/bin/freeswitch ]; then
        log_info "FreeSWITCH is installed on this server"
        prompt_yes_no "Set it up for CallSign? Its settings are replaced (a copy is kept)" "y" CONFIGURE_FREESWITCH
    else
        prompt_yes_no "Run FreeSWITCH in Docker with the rest? (recommended; the first build takes 15-40 minutes)" "y" FREESWITCH_IN_DOCKER
        if [ "$FREESWITCH_IN_DOCKER" = "true" ]; then
            COMPOSE_PROFILES=freeswitch
        else
            INSTALL_FREESWITCH=true
            echo ""
            log_info "FreeSWITCH will be installed on this server from SignalWire packages"
            log_info "Get a free token at: https://freeswitch.signalwire.com/"
            echo ""
            prompt "SignalWire token (leave empty to skip official packages)" "" SIGNALWIRE_TOKEN
        fi
    fi

    # Behind NAT, callers have to be told the public address or there is no sound
    FREESWITCH_PUBLIC_IP=""
    local own_ip guess
    own_ip=$(ip -4 route get 1.1.1.1 2>/dev/null | sed -n 's/.* src \([0-9.]*\).*/\1/p' || true)
    if [ "$DOMAIN" != "localhost" ] && [[ "$own_ip" =~ ^(10\.|192\.168\.|172\.(1[6-9]|2[0-9]|3[01])\.|100\.(6[4-9]|[7-9][0-9]|1[01][0-9]|12[0-7])\.) ]]; then
        echo ""
        log_info "This server's own address ($own_ip) is private: carriers and phones outside need its public one"
        guess=$(getent ahostsv4 "$DOMAIN" 2>/dev/null | awk 'NR==1{print $1}' || true)
        prompt "Public IP address" "$guess" FREESWITCH_PUBLIC_IP
    fi

    # FreeSWITCH connection settings
    echo ""
    FREESWITCH_HOST="127.0.0.1"
    prompt "FreeSWITCH ESL port" "8021" FREESWITCH_ESL_PORT
    if [ "$COMPOSE_PROFILES" = "freeswitch" ]; then
        FREESWITCH_ESL_PASSWORD=$(generate_random_string 16)
        log_success "FreeSWITCH ESL password generated"
    else
        prompt "FreeSWITCH ESL password" "$(generate_random_string 16)" FREESWITCH_ESL_PASSWORD
    fi
}

collect_email_config() {
    echo ""
    echo -e "${CYAN}=== Email Configuration (Optional) ===${NC}"
    echo ""
    
    prompt_yes_no "Configure SMTP for email notifications?" "n" CONFIGURE_EMAIL
    
    if [ "$CONFIGURE_EMAIL" = "true" ]; then
        prompt "SMTP host" "smtp.gmail.com" SMTP_HOST
        prompt "SMTP port" "587" SMTP_PORT
        prompt "SMTP username" "" SMTP_USER
        prompt_password "SMTP password" SMTP_PASSWORD
        prompt "From email address" "noreply@$DOMAIN" SMTP_FROM
    else
        SMTP_HOST=""
        SMTP_PORT="587"
        SMTP_USER=""
        SMTP_PASSWORD=""
        SMTP_FROM=""
    fi
}

collect_transcription_config() {
    echo ""
    echo -e "${CYAN}=== Transcription Configuration (Optional) ===${NC}"
    echo ""
    
    prompt_yes_no "Enable voicemail/recording transcription?" "n" ENABLE_TRANSCRIPTION
    
    if [ "$ENABLE_TRANSCRIPTION" = "true" ]; then
        echo ""
        echo "Available providers:"
        echo "  1) whisper  - Local Whisper or OpenAI API"
        echo "  2) deepgram - Deepgram (cloud)"
        echo "  3) assemblyai - AssemblyAI (cloud)"
        echo "  4) custom - Custom API endpoint"
        echo ""
        prompt "Select provider (1-4)" "1" TRANSCRIPTION_CHOICE
        
        case $TRANSCRIPTION_CHOICE in
            1) TRANSCRIPTION_PROVIDER="whisper";;
            2) TRANSCRIPTION_PROVIDER="deepgram"
               prompt "Deepgram API key" "" DEEPGRAM_API_KEY;;
            3) TRANSCRIPTION_PROVIDER="assemblyai"
               prompt "AssemblyAI API key" "" ASSEMBLYAI_API_KEY;;
            4) TRANSCRIPTION_PROVIDER="custom"
               prompt "Custom transcription API URL" "" CUSTOM_TRANSCRIPTION_URL;;
            *) TRANSCRIPTION_PROVIDER="whisper";;
        esac
    else
        TRANSCRIPTION_PROVIDER="whisper"
    fi
}

collect_tts_config() {
    echo ""
    echo -e "${CYAN}=== Text-to-Speech Configuration (Optional) ===${NC}"
    echo ""
    
    prompt_yes_no "Enable Text-to-Speech for IVR/announcements?" "n" ENABLE_TTS
    
    if [ "$ENABLE_TTS" = "true" ]; then
        echo ""
        echo "Available providers:"
        echo "  1) edge    - Microsoft Edge TTS (free)"
        echo "  2) openai  - OpenAI TTS"
        echo "  3) elevenlabs - ElevenLabs"
        echo "  4) piper   - Piper TTS (local)"
        echo ""
        prompt "Select provider (1-4)" "1" TTS_CHOICE
        
        case $TTS_CHOICE in
            1) TTS_PROVIDER="edge";;
            2) TTS_PROVIDER="openai"
               prompt "OpenAI API key" "" OPENAI_API_KEY;;
            3) TTS_PROVIDER="elevenlabs"
               prompt "ElevenLabs API key" "" ELEVENLABS_API_KEY;;
            4) TTS_PROVIDER="piper";;
            *) TTS_PROVIDER="edge";;
        esac
    else
        TTS_PROVIDER="edge"
    fi
}

# ============================================================================
# Generate Configuration Files
# ============================================================================

generate_env_file() {
    # Safety guard: bail if file exists and overwrite was not confirmed
    if [ -f "$ENV_FILE" ] && [ "${OVERWRITE_CONFIG:-false}" = "false" ]; then
        log_warning ".env file already exists. Skipping generation to preserve existing configuration."
        return 0
    fi
    
    log_info "Generating .env file..."

    local site_url="http://$DOMAIN" public_url=""
    [ "$SSL_ENABLED" = "true" ] && site_url="https://$DOMAIN"
    [ "$DOMAIN" != "localhost" ] && public_url="$site_url"
    
    cat > "$ENV_FILE" << EOF
# ============================================================================
# CallSign Environment Configuration
# Generated by configure.sh on $(date)
# ============================================================================

# ===================================
# Domain & SSL
# ===================================
DOMAIN=$DOMAIN
SSL_ENABLED=$SSL_ENABLED
ADMIN_PANEL_URL=$site_url/admin
# Where phones get their settings, and links in texts and webhooks point
PUBLIC_URL=$public_url

# New tenants and your own numbers start with it
DEFAULT_COUNTRY=${DEFAULT_COUNTRY:-US}

# ===================================
# Database (PostgreSQL)
# ===================================
POSTGRES_USER=$POSTGRES_USER
POSTGRES_PASSWORD=$POSTGRES_PASSWORD
POSTGRES_DB=$POSTGRES_DB
POSTGRES_HOST=127.0.0.1
POSTGRES_PORT=5432

# ===================================
# Redis
# ===================================
REDIS_HOST=127.0.0.1
REDIS_PORT=6379
REDIS_PASSWORD=

# ===================================
# ClickHouse (Analytics)
# ===================================
CLICKHOUSE_HOST=127.0.0.1
CLICKHOUSE_PORT=9000
CLICKHOUSE_HTTP_PORT=8123
CLICKHOUSE_DB=callsign
CLICKHOUSE_USER=default
CLICKHOUSE_PASSWORD=
CLICKHOUSE_ENABLED=false

# ===================================
# API Server
# ===================================
API_PORT=8080
# Only the proxy and FreeSWITCH on this server reach it
API_HOST=127.0.0.1
API_ENV=production
API_DEBUG=false

# Initial system admin (only used when the database has no users yet)
DEFAULT_ADMIN_USERNAME=admin
DEFAULT_ADMIN_EMAIL=admin@$DOMAIN
DEFAULT_ADMIN_PASSWORD=$DEFAULT_ADMIN_PASSWORD

# Logging
LOG_METHOD=standard
LOG_LEVEL=info

# JWT Settings
JWT_SECRET=$JWT_SECRET
JWT_EXPIRY=24h
JWT_REFRESH_EXPIRY=168h

# ===================================
# FreeSWITCH
# ===================================
FREESWITCH_HOST=$FREESWITCH_HOST
FREESWITCH_ESL_PORT=$FREESWITCH_ESL_PORT
FREESWITCH_ESL_PASSWORD=$FREESWITCH_ESL_PASSWORD
FREESWITCH_XML_CURL_URL=http://127.0.0.1:8080/api/freeswitch
FREESWITCH_API_KEY=$FREESWITCH_API_KEY
ESL_OUTBOUND_ADDR=127.0.0.1:9001
# "freeswitch": docker compose runs FreeSWITCH as well
COMPOSE_PROFILES=$COMPOSE_PROFILES
FREESWITCH_ESL_LISTEN_IP=127.0.0.1
# Set when this server's own address is private
FREESWITCH_PUBLIC_IP=$FREESWITCH_PUBLIC_IP

# ===================================
# Encryption
# ===================================
ENCRYPTION_KEY=$ENCRYPTION_KEY
ENCRYPTION_SALT=$ENCRYPTION_SALT

# ===================================
# Internal API Security
# ===================================
INTERNAL_API_KEY=$INTERNAL_API_KEY

# IP sentry: bans IPs after repeated SIP auth failures / scanner calls.
# log-only records bans without blocking; set nft (or ipset) to enforce.
SENTRY_ENABLED=true
SENTRY_BACKEND=log-only
SENTRY_FAIL_THRESHOLD=5
SENTRY_FAIL_WINDOW=60s
SENTRY_BAN_DURATIONS=10m,1h,24h
SENTRY_WHITELIST=

# ===================================
# Monitoring
# ===================================
GRAFANA_USER=admin
GRAFANA_PASSWORD=$(generate_random_string 12)
LOKI_URL=http://127.0.0.1:3100
LOKI_ENABLED=false

# ===================================
# CORS
# ===================================
CORS_ORIGINS=$site_url

# ===================================
# File Storage
# ===================================
STORAGE_PATH=/var/lib/callsign
RECORDINGS_PATH=/var/lib/callsign/recordings
VOICEMAIL_PATH=/var/lib/callsign/voicemail
FAX_PATH=/var/lib/callsign/fax
TRANSCRIPTIONS_PATH=/var/lib/callsign/transcriptions

# ===================================
# Email (SMTP)
# ===================================
SMTP_HOST=$SMTP_HOST
SMTP_PORT=$SMTP_PORT
SMTP_USER=$SMTP_USER
SMTP_PASSWORD=$SMTP_PASSWORD
SMTP_FROM=$SMTP_FROM

# ===================================
# Transcription
# ===================================
ENABLE_TRANSCRIPTION=$ENABLE_TRANSCRIPTION
TRANSCRIPTION_PROVIDER=$TRANSCRIPTION_PROVIDER
TRANSCRIPTION_MODE=simple
WHISPER_MODEL=base
DEEPGRAM_API_KEY=${DEEPGRAM_API_KEY:-}
ASSEMBLYAI_API_KEY=${ASSEMBLYAI_API_KEY:-}
CUSTOM_TRANSCRIPTION_URL=${CUSTOM_TRANSCRIPTION_URL:-}

# ===================================
# Text-to-Speech
# ===================================
ENABLE_TTS=$ENABLE_TTS
TTS_PROVIDER=$TTS_PROVIDER
TTS_DEFAULT_VOICE=en-US-JennyNeural
TTS_DEFAULT_LANGUAGE=en-US
OPENAI_API_KEY=${OPENAI_API_KEY:-}
ELEVENLABS_API_KEY=${ELEVENLABS_API_KEY:-}

# ===================================
# Feature Flags
# ===================================
ENABLE_FAX=true
ENABLE_SMS=true
ENABLE_WEBRTC=true
ENABLE_CALL_RECORDING=true
ENABLE_VOICEMAIL_TRANSCRIPTION=${ENABLE_TRANSCRIPTION}
EOF

    log_success ".env file generated"
}

generate_caddyfile() {
    log_info "Generating Caddyfile..."
    
    mkdir -p "$SCRIPT_DIR/docker/caddy"

    {
        echo "# CallSign Caddyfile, written by configure.sh"
        if [ "$SSL_ENABLED" = "true" ]; then
            cat << EOF
{
    email admin@$DOMAIN
    # Certificates for tenants' own domains, the first time each is opened.
    # CallSign says which domains are tenants'.
    on_demand_tls {
        ask http://127.0.0.1:8080/api/tls/allowed
    }
}
EOF
        else
            cat << 'EOF'
{
    auto_https off
    admin off
}
EOF
        fi
        cat << 'EOF'

(callsign) {
    # The browser phone: on to FreeSWITCH, which listens for it here only
    handle /sip {
        reverse_proxy 127.0.0.1:5066
    }

    # The API, with its WebSockets
    handle /api/* {
        reverse_proxy 127.0.0.1:8080
    }

    # The website
    handle {
        reverse_proxy 127.0.0.1:5173
    }

    header {
        X-Content-Type-Options nosniff
        X-Frame-Options SAMEORIGIN
        Referrer-Policy strict-origin-when-cross-origin
    }

    log {
        output stdout
        format console
    }
}

EOF
        if [ "$SSL_ENABLED" = "true" ]; then
            cat << EOF
$DOMAIN {
    import callsign
}

# Tenants' own domains, pointed at this server
https:// {
    tls {
        on_demand
    }
    import callsign
}
EOF
        else
            printf ':80 {\n    import callsign\n}\n'
        fi
    } > "$SCRIPT_DIR/docker/caddy/Caddyfile"

    log_success "Caddyfile generated"
}

# ============================================================================
# Main Execution
# ============================================================================

main() {
    clear
    print_banner
    
    echo "This script will configure CallSign PBX for deployment."
    echo ""
    
    # Check prerequisites before any interactive prompts
    check_prerequisites
    
    echo ""
    echo -e "${YELLOW}Prerequisites:${NC}"
    echo "  • Docker and Docker Compose installed"
    echo "  • A domain name pointing at this server, for anything but a local trial"
    echo ""
    
    read -p "Press Enter to continue or Ctrl+C to cancel..."
    
    # Check if configuration already exists (idempotency guard)
    if [ -f "$ENV_FILE" ]; then
        log_warning "Configuration file already exists at $ENV_FILE"
        prompt_yes_no "Configuration already exists. Overwrite?" "n" OVERWRITE_CONFIG
        
        if [ "$OVERWRITE_CONFIG" = "false" ]; then
            log_info "Exiting without changes. To reconfigure, run this script again and choose yes."
            exit 0
        fi
        log_info "Proceeding with overwrite..."
    fi
    
    # Collect configuration
    collect_domain_config
    collect_database_config
    collect_security_config
    collect_freeswitch_config
    collect_email_config
    collect_transcription_config
    collect_tts_config
    
    # Generate files
    echo ""
    echo -e "${CYAN}=== Generating Configuration Files ===${NC}"
    echo ""
    
    generate_env_file
    generate_caddyfile
    
    # Summary
    echo ""
    echo -e "${GREEN}============================================${NC}"
    echo -e "${GREEN}Configuration Complete!${NC}"
    echo -e "${GREEN}============================================${NC}"
    echo ""
    echo "Generated files:"
    echo "  • .env                           - Environment configuration"
    echo "  • docker/caddy/Caddyfile        - Caddy reverse proxy config"
    echo ""
    echo "Next steps:"
    echo ""
    echo "  1. Open the firewall: 80 and 443 TCP (website), 5060 UDP and TCP and"
    echo "     5061 TCP (phones), 5080 UDP and TCP (carriers), 16384-32768 UDP"
    echo "     (sound). Close the rest."
    echo ""
    echo "  2. Start CallSign services:"
    echo "     $DOCKER_COMPOSE up -d --build"
    if [ "$INSTALL_FREESWITCH" = "true" ] || [ "$CONFIGURE_FREESWITCH" = "true" ]; then
        echo "     sudo systemctl restart freeswitch"
    fi
    echo ""
    echo "  3. Access the admin panel:"
    if [ "$SSL_ENABLED" = "true" ]; then
        echo "     https://$DOMAIN/admin"
    else
        echo "     http://$DOMAIN/admin"
    fi
    echo ""
    echo "  4. Default admin credentials:"
    echo "     Username: admin  (email: admin@$DOMAIN)"
    echo "     Password: $DEFAULT_ADMIN_PASSWORD"
    echo "     (also saved in .env as DEFAULT_ADMIN_PASSWORD; change it after first login)"
    echo ""
    
    # FreeSWITCH on this server rather than in Docker
    if [ "$INSTALL_FREESWITCH" = "true" ] || [ "$CONFIGURE_FREESWITCH" = "true" ]; then
        local only=""
        [ "$INSTALL_FREESWITCH" = "true" ] || only="--configure-only"
        echo ""
        echo -e "${CYAN}=== Setting up FreeSWITCH ===${NC}"
        echo ""
        # It reads the passwords and addresses from .env
        if [ "$EUID" -eq 0 ]; then
            SIGNALWIRE_TOKEN="${SIGNALWIRE_TOKEN:-}" bash "$SCRIPT_DIR/install/freeswitch/install.sh" $only
        else
            log_info "FreeSWITCH setup requires root privileges"
            sudo SIGNALWIRE_TOKEN="${SIGNALWIRE_TOKEN:-}" bash "$SCRIPT_DIR/install/freeswitch/install.sh" $only
        fi
    fi

    # Ask to start Docker
    prompt_yes_no "Start CallSign Docker services now?" "y" START_NOW
    
    if [ "$START_NOW" = "true" ]; then
        log_info "Building and starting services..."
        $DOCKER_COMPOSE up -d --build

        if [ "$INSTALL_FREESWITCH" = "true" ] || [ "$CONFIGURE_FREESWITCH" = "true" ]; then
            log_info "Starting FreeSWITCH, once CallSign answers..."
            if [ "$EUID" -eq 0 ]; then
                systemctl restart freeswitch
            else
                sudo systemctl restart freeswitch
            fi
        fi

        echo ""
        log_success "CallSign is starting!"
        echo ""
        echo "View logs: $DOCKER_COMPOSE logs -f"
        echo ""
    fi
}

# Run main function
main "$@"
