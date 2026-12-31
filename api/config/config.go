package config

import (
	"callsign/database"
	"fmt"
	"net/netip"
	"os"
	"strconv"
	"strings"
)

// Config holds all configuration for the application
type Config struct {
	// Server settings
	ServerHost string
	ServerPort string
	// ServerName is what this server is called among those that use the
	// database (default: the machine's name).
	ServerName string
	// PeerAddress is the other server of a standby pair (host or host:port),
	// and PeerListen where this one answers it.
	PeerAddress string
	// ServerAddress is where other servers reach this one, when several share
	// the load (host or host:port). Empty, it works alone.
	ServerAddress string
	// ServerSIP is where they send it calls, when that isn't the address its
	// external SIP profile is on.
	ServerSIP string
	// KeepCopies: a server that shares the load keeps copies of another one's
	// tenant files. CopiesPath has the lists of what they are.
	KeepCopies bool
	CopiesPath string
	PeerListen string

	// Database settings
	DBHost     string
	DBPort     string
	DBUser     string
	DBPassword string
	DBName     string
	DBSSLMode  string
	// Several databases, of which one is the main one: DBHost is then a list.
	DBSeenPath string        // keeps which was the latest
	Databases  *database.Set // set by models.FindDatabase; nil for a single one

	// JWT settings
	JWTSecret     string
	JWTExpiration int // hours

	// CORS settings
	CORSOrigins []string

	// EgressAllowedCIDRs are private ranges that tenant-configured URLs
	// (webhooks, contact sync, IVR web requests…) may reach anyway, e.g. an
	// on-premises server on a site's LAN. Everything private is blocked
	// otherwise. EGRESS_ALLOWED_CIDRS, comma-separated.
	// DefaultCountry is where the provider is (models.DefaultCountry), as GB
	DefaultCountry string

	EgressAllowedCIDRs []string

	// FreeSWITCH settings
	FreeSwitchHost     string
	FreeSwitchPort     int
	FreeSwitchPassword string
	FreeSwitchAPIKey   string // API key for XML CURL authentication

	// ESLOutboundAddr is the single outbound ESL socket address that every
	// call-handling module shares (FreeSWITCH connects here from the dialplan)
	ESLOutboundAddr string

	// ClickHouse settings (for CDR storage)
	ClickHouseEnabled bool
	ClickHouseHost    string
	ClickHousePort    string
	ClickHouseDB      string
	ClickHouseUser    string
	ClickHousePass    string

	// Logging settings
	LogLevel  string // debug, info, warn, error
	LogFormat string // json, text
	LogMethod string // standard (stdout only), loki (stdout + Loki push)

	// Loki settings
	LokiEnabled  bool
	LokiPushURL  string
	LokiUsername string
	LokiPassword string
	LokiJob      string

	// Internal API settings
	InternalAPIKey string // Key for internal service auth (fail2ban, etc.)

	// IP sentry: bans source IPs after repeated SIP auth failures / scans
	SentryEnabled         bool
	SentryBackend         string // auto, nft, ipset or log-only
	SentryFailThreshold   int
	SentryFailWindow      string // Go duration
	SentryBanDurations    string // comma-separated Go durations; past the end the last again, or "permanent"
	SentryWhitelist       string // comma-separated IPs/CIDRs that are never banned
	SentryJanitorInterval string // Go duration
	SentryCountUnrouted   bool   // count unauthenticated inbound calls with no route as failures

	// Storage Paths
	FirmwarePath       string // Path for firmware file storage
	MediaBasePath      string // Base path for media files (sounds, music)
	BackupPath         string // System backups (BACKUP_PATH)
	ProvisioningPath   string // Path for provisioning config files
	SIPProfilesPath    string // Path for FreeSWITCH SIP profile XML files
	FreeSwitchConfPath string // Path for FreeSWITCH configuration directory

	// Telnyx messaging settings
	TelnyxAPIKey           string
	TelnyxMessagingProfile string
	TelnyxWebhookSecret    string // the Telnyx public key (TELNYX_PUBLIC_KEY)
	// MessagingInsecureWebhooks accepts unsigned carrier webhooks (for
	// development only).
	MessagingInsecureWebhooks bool

	// Media transcoding settings
	MaxMMSSizeKB    int
	FFmpegPath      string
	TranscodeTmpDir string

	// TTS caching
	TTSCachePath string // Directory for cached TTS audio files

	// Encryption settings
	EncryptionKey  string // Master key for data-at-rest encryption (required)
	EncryptionSalt string // Salt for key derivation (required)

	// AI TTS API keys
	ElevenLabsAPIKey string
	OpenAIAPIKey     string
	TTSDefaultEngine string // Default engine: "flite", "elevenlabs", "openai"

	// WebRTC / Softphone settings
	SIPWssURL   string // WebSocket URL for SIP.js (e.g., wss://sip.example.com:7443)
	SIPDomain   string // SIP domain for registration (e.g., sip.example.com)
	STUNServers string // Comma-separated STUN server URLs
	TURNServers string // Comma-separated TURN server URLs (format: url,username,credential)

	// PublicURL is where people and other systems reach this PBX's web
	// address, e.g. https://pbx.example.com. Links in fax webhooks use it;
	// without it the document is sent inline.
	PublicURL string

	// ProxyDataPath is the web proxy's data folder, where its certificates are.
	ProxyDataPath string

	// LiveMediaURL is where FreeSWITCH opens a call's audio stream (live
	// transcription), without the token: ws://<api>/api/live-media.
	// Default: this API on 127.0.0.1, as FreeSWITCH reaches it for xml_curl.
	LiveMediaURL string
	// LiveMaxStreams caps calls streaming at once on this server (all tenants).
	LiveMaxStreams int
}

// Load reads configuration from environment variables
func Load() *Config {
	return &Config{
		// Server - matches API_HOST, API_PORT from docker-compose
		ServerHost:    getEnv("API_HOST", "0.0.0.0"),
		ServerPort:    getEnv("API_PORT", "8080"),
		ServerName:    getEnv("SERVER_NAME", ""),
		PeerAddress:   getEnv("PEER_ADDRESS", ""),
		ServerAddress: strings.TrimSpace(getEnv("SERVER_ADDRESS", "")),
		ServerSIP:     strings.TrimSpace(getEnv("SERVER_SIP_ADDRESS", "")),
		KeepCopies:    getEnvAsBool("KEEP_COPIES", true),
		CopiesPath:    getEnv("COPIES_PATH", "/var/lib/callsign/copies"),
		PeerListen:    getEnv("PEER_LISTEN", ":8090"),

		// Database - matches POSTGRES_* from docker-compose
		DBHost:     getEnv("POSTGRES_HOST", "localhost"),
		DBPort:     getEnv("POSTGRES_PORT", "5432"),
		DBUser:     getEnv("POSTGRES_USER", "callsign"),
		DBPassword: getEnv("POSTGRES_PASSWORD", ""),
		DBName:     getEnv("POSTGRES_DB", "callsign"),
		DBSSLMode:  getEnv("POSTGRES_SSLMODE", "disable"),
		DBSeenPath: getEnv("DATABASE_SEEN_PATH", "/var/lib/callsign/database.json"),

		// JWT
		JWTSecret:     getEnv("JWT_SECRET", ""),
		JWTExpiration: getEnvAsInt("JWT_EXPIRATION_HOURS", 24),

		// CORS
		CORSOrigins: splitList(getEnv("CORS_ORIGINS", "")),

		DefaultCountry: getEnv("DEFAULT_COUNTRY", ""),

		EgressAllowedCIDRs: splitList(getEnv("EGRESS_ALLOWED_CIDRS", "")),

		// FreeSWITCH - matches FREESWITCH_* from docker-compose
		FreeSwitchHost:     getEnv("FREESWITCH_HOST", "127.0.0.1"),
		FreeSwitchPort:     getEnvAsInt("FREESWITCH_ESL_PORT", 8021),
		FreeSwitchPassword: getEnv("FREESWITCH_ESL_PASSWORD", "ClueCon"),
		FreeSwitchAPIKey:   getEnv("FREESWITCH_API_KEY", ""),

		// Outbound ESL socket shared by all modules
		ESLOutboundAddr: getEnv("ESL_OUTBOUND_ADDR", "127.0.0.1:9001"),

		// ClickHouse - matches CLICKHOUSE_* from docker-compose
		ClickHouseEnabled: getEnvAsBool("CLICKHOUSE_ENABLED", false),
		ClickHouseHost:    getEnv("CLICKHOUSE_HOST", "127.0.0.1"),
		ClickHousePort:    getEnv("CLICKHOUSE_PORT", "9000"),
		ClickHouseDB:      getEnv("CLICKHOUSE_DB", "callsign"),
		ClickHouseUser:    getEnv("CLICKHOUSE_USER", "default"),
		ClickHousePass:    getEnv("CLICKHOUSE_PASSWORD", ""),

		// Logging
		LogLevel:  getEnv("LOG_LEVEL", "info"),
		LogFormat: getEnv("LOG_FORMAT", "text"),
		LogMethod: getEnv("LOG_METHOD", "standard"),

		// Loki - matches LOKI_URL from docker-compose
		LokiEnabled:  getEnvAsBool("LOKI_ENABLED", false),
		LokiPushURL:  getEnv("LOKI_URL", ""),
		LokiUsername: getEnv("LOKI_USERNAME", ""),
		LokiPassword: getEnv("LOKI_PASSWORD", ""),
		LokiJob:      getEnv("LOKI_JOB", "callsign-api"),

		// Internal API
		InternalAPIKey: getEnv("INTERNAL_API_KEY", ""),

		SentryEnabled:         getEnvAsBool("SENTRY_ENABLED", true),
		SentryBackend:         getEnv("SENTRY_BACKEND", "auto"),
		SentryFailThreshold:   getEnvAsInt("SENTRY_FAIL_THRESHOLD", 5),
		SentryFailWindow:      getEnv("SENTRY_FAIL_WINDOW", "60s"),
		SentryBanDurations:    getEnv("SENTRY_BAN_DURATIONS", "10m,1h,24h"),
		SentryWhitelist:       getEnv("SENTRY_WHITELIST", ""),
		SentryJanitorInterval: getEnv("SENTRY_JANITOR_INTERVAL", "60s"),
		SentryCountUnrouted:   getEnvAsBool("SENTRY_COUNT_UNROUTED", true),

		// Storage Paths
		FirmwarePath:       getEnv("FIRMWARE_PATH", "/usr/share/freeswitch/firmware"),
		MediaBasePath:      getEnv("MEDIA_PATH", "/usr/share/freeswitch/sounds"),
		BackupPath:         getEnv("BACKUP_PATH", "/var/lib/callsign/backups"),
		ProvisioningPath:   getEnv("PROVISIONING_PATH", "/var/lib/freeswitch/provisioning"),
		SIPProfilesPath:    getEnv("SIP_PROFILES_PATH", "/etc/freeswitch/sip_profiles"),
		FreeSwitchConfPath: getEnv("FREESWITCH_CONF_PATH", "/etc/freeswitch"),

		// Telnyx
		TelnyxAPIKey:              getEnv("TELNYX_API_KEY", ""),
		TelnyxMessagingProfile:    getEnv("TELNYX_MESSAGING_PROFILE_ID", ""),
		TelnyxWebhookSecret:       getEnv("TELNYX_PUBLIC_KEY", getEnv("TELNYX_WEBHOOK_SECRET", "")),
		MessagingInsecureWebhooks: getEnv("MESSAGING_INSECURE_WEBHOOKS", "") == "true",

		// Media transcoding
		MaxMMSSizeKB:    getEnvAsInt("MAX_MMS_SIZE_KB", 600),
		FFmpegPath:      getEnv("FFMPEG_PATH", "ffmpeg"),
		TranscodeTmpDir: getEnv("TRANSCODE_TMP_DIR", "/tmp/callsign-transcode"),

		// TTS cache
		TTSCachePath: getEnv("TTS_CACHE_PATH", getEnv("MEDIA_PATH", "/usr/share/freeswitch/sounds")+"/tts_cache"),

		// Encryption
		EncryptionKey:  getEnv("ENCRYPTION_KEY", ""),
		EncryptionSalt: getEnv("ENCRYPTION_SALT", ""),

		// AI TTS API keys
		ElevenLabsAPIKey: getEnv("ELEVENLABS_API_KEY", ""),
		OpenAIAPIKey:     getEnv("OPENAI_API_KEY", ""),
		TTSDefaultEngine: getEnv("TTS_DEFAULT_ENGINE", "flite"),

		// WebRTC / Softphone
		SIPWssURL:     ownAddress("SIP_WSS_URL"),
		SIPDomain:     ownAddress("SIP_DOMAIN"),
		STUNServers:   getEnv("STUN_SERVERS", "stun:stun.l.google.com:19302"),
		TURNServers:   getEnv("TURN_SERVERS", ""),
		PublicURL:     strings.TrimRight(ownAddress("PUBLIC_URL"), "/"),
		ProxyDataPath: getEnv("PROXY_DATA_PATH", "/caddy"),

		LiveMediaURL:   strings.TrimRight(getEnv("LIVE_MEDIA_URL", "ws://127.0.0.1:"+getEnv("API_PORT", "8080")+"/api/live-media"), "/"),
		LiveMaxStreams: getEnvAsInt("LIVE_TRANSCRIPTION_MAX_STREAMS", 50),
	}
}

// getEnv retrieves an environment variable or returns a default value
func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

// ownAddress is an address setting, unless it's still a placeholder from
// .env.example: example.com is nobody's.
func ownAddress(key string) string {
	v := os.Getenv(key)
	if strings.Contains(strings.ToLower(v), ".example.com") {
		return ""
	}
	return v
}

// getEnvAsInt retrieves an environment variable as integer or returns a default
func getEnvAsInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intVal, err := strconv.Atoi(value); err == nil {
			return intVal
		}
	}
	return defaultValue
}

// getEnvAsBool retrieves an environment variable as boolean or returns a default
func getEnvAsBool(key string, defaultValue bool) bool {
	if value := os.Getenv(key); value != "" {
		if boolVal, err := strconv.ParseBool(value); err == nil {
			return boolVal
		}
	}
	return defaultValue
}

// splitList splits a comma-separated env value, dropping blanks.
func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// Validate refuses configurations that would leave the API open:
//   - an empty or short JWT_SECRET lets anyone sign their own admin token;
//   - an empty FREESWITCH_API_KEY leaves the FreeSWITCH config endpoints,
//     which return SIP credentials and gateway passwords, open to anyone;
//   - an empty INTERNAL_API_KEY used to fall back to a well-known default.
//
// configure.sh generates all three.
func (c *Config) Validate() error {
	var problems []string
	if len(c.JWTSecret) < 32 {
		problems = append(problems, "JWT_SECRET must be at least 32 characters")
	}
	if len(c.FreeSwitchAPIKey) < 16 {
		problems = append(problems, "FREESWITCH_API_KEY must be at least 16 characters (FreeSWITCH sends it as the xml_curl Basic Auth password)")
	}
	if len(c.InternalAPIKey) < 16 {
		problems = append(problems, "INTERNAL_API_KEY must be at least 16 characters")
	}
	for _, cidr := range c.EgressAllowedCIDRs {
		if _, err := netip.ParsePrefix(cidr); err != nil {
			if _, err := netip.ParseAddr(cidr); err != nil {
				problems = append(problems, fmt.Sprintf("EGRESS_ALLOWED_CIDRS: %q is not a CIDR or IP address", cidr))
			}
		}
	}
	if c.ServerAddress != "" && c.PeerAddress != "" {
		problems = append(problems, "SERVER_ADDRESS and PEER_ADDRESS can't both be set: a server that shares the load can't have a standby yet")
	}
	if c.ServerAddress != "" && c.EncryptionKey == "" {
		problems = append(problems, "SERVER_ADDRESS needs ENCRYPTION_KEY, the same on every server")
	}
	for _, o := range c.CORSOrigins {
		if o == "*" {
			problems = append(problems, "CORS_ORIGINS must list origins, not \"*\" (credentials are allowed)")
		}
	}
	if len(problems) > 0 {
		return fmt.Errorf("unsafe configuration: %s; run ./configure.sh or set them in .env", strings.Join(problems, "; "))
	}
	return nil
}

// DatabaseHost is the address of the database in use.
func (c *Config) DatabaseHost() string {
	if c.Databases != nil {
		return c.Databases.Current()
	}
	return c.DBHost
}

// OpenDatabases is the databases POSTGRES_HOST lists, nil when it's only one.
func (c *Config) OpenDatabases() (*database.Set, error) {
	hosts := database.Split(c.DBHost)
	if len(hosts) < 2 {
		return nil, nil
	}
	return database.New(database.Settings{Hosts: hosts, Port: c.DBPort, User: c.DBUser, Password: c.DBPassword,
		Name: c.DBName, SSL: c.DBSSLMode, Seen: c.DBSeenPath})
}
