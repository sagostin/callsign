package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// Gateway represents a SIP trunk/gateway for outbound calling
type Gateway struct {
	ID        uint           `json:"id" gorm:"primaryKey"`
	UUID      uuid.UUID      `json:"uuid" gorm:"type:uuid;uniqueIndex;not null"`
	CreatedAt time.Time      `json:"created_at"`
	UpdatedAt time.Time      `json:"updated_at"`
	DeletedAt gorm.DeletedAt `json:"-" gorm:"index"`

	// Tenant association (null = system-wide gateway)
	TenantID *uint   `json:"tenant_id" gorm:"index"`
	Tenant   *Tenant `json:"-" gorm:"foreignKey:TenantID"`

	// ByTenant: the tenant added it itself (tenant_trunk.go). Calls are let
	// in from the trunk's address and InboundFrom, unless it's OutboundOnly.
	ByTenant bool `json:"by_tenant" gorm:"not null;default:false"`
	// Server is the one that signs in to a provider's trunk, when several
	// share the load: signed in twice, the carrier rings one or the other.
	Server       string `json:"server" gorm:"size:255;not null;default:''"`
	InboundFrom  string `json:"inbound_from" gorm:"type:text"`
	OutboundOnly bool   `json:"outbound_only" gorm:"not null;default:false"`

	// Gateway identification
	GatewayName string `json:"gateway_name" gorm:"not null"`
	Description string `json:"description"`
	// No gorm default: GORM replaces a false with the column default on insert,
	// so false could never be stored. Handlers default omitted values instead.
	Enabled bool `json:"enabled"`

	// Profile association
	ProfileName string `json:"profile_name" gorm:"default:'external'"` // Which SIP profile to use

	// Authentication
	Username     string `json:"username"`
	Password     string `json:"-"`             // Never expose
	AuthUsername string `json:"auth_username"` // If different from username
	Realm        string `json:"realm"`

	// Connection settings
	Proxy         string `json:"proxy" gorm:"not null"` // e.g., "sip.provider.com"
	RegisterProxy string `json:"register_proxy"`        // If different from proxy
	FromUser      string `json:"from_user"`
	FromDomain    string `json:"from_domain"`
	Extension     string `json:"extension"` // Extension to use for inbound

	// Transport
	Transport string `json:"transport" gorm:"default:'udp'"` // udp, tcp, tls

	// Registration
	Register          bool   `json:"register"` // no gorm default: see Enabled
	RegisterTransport string `json:"register_transport"`
	ExpireSeconds     int    `json:"expire_seconds" gorm:"default:3600"`
	RetrySeconds      int    `json:"retry_seconds" gorm:"default:30"`

	// Caller ID
	CallerIDInFrom bool `json:"caller_id_in_from" gorm:"default:false"`

	// SIPHeaders go on every call out (sip_headers.go). Headers is what the
	// API takes and shows of them: the values only on the way in.
	SIPHeaders []SIPHeader `json:"-" gorm:"serializer:json;type:text"`
	Headers    []SIPHeader `json:"sip_headers" gorm:"-"`

	// Codec preferences
	CodecPrefs string `json:"codec_prefs"`

	// Channels/limits
	Channels int `json:"channels" gorm:"default:0"` // 0 = unlimited

	// Ping (keepalive)
	Ping string `json:"ping"`

	// Contact params
	ContactParams string `json:"contact_params"`

	// Context for inbound calls
	Context string `json:"context" gorm:"default:'public'"`

	// Legacy dial format fields — routing now configured via NumberGroup.RoutingRules
	// These fields are kept for backwards compatibility but no longer used in the UI.
	// TODO: Remove after migration period
	DialFormat          string `json:"dial_format" gorm:"default:'e164'"`
	InternationalPrefix string `json:"international_prefix" gorm:"default:'011'"`

	// Rate limiting and routing
	RouteTag string `json:"route_tag"` // Tag for dial plan routing

	// Status (read-only, updated by FreeSWITCH events)
	Status     string     `json:"status" gorm:"-"`
	LastStatus *time.Time `json:"last_status"`
}

// BeforeCreate generates UUID
func (g *Gateway) BeforeCreate(tx *gorm.DB) error {
	g.UUID = uuid.New()
	return nil
}

// HiddenFromVar holds the From address of a call whose caller hides their
// number (*67); it is unset on other calls.
const HiddenFromVar = "callsign_hidden_from"

// HiddenFrom is the address such a call shows (RFC 3323). The number still
// goes to the carrier in P-Asserted-Identity, marked private.
const HiddenFrom = "sip:anonymous@anonymous.invalid"

// DialString calls number through the gateway for a caller. A gateway that
// sends the caller's number in From must not on a hidden call: the switch
// hides only the name there.
func (g *Gateway) DialString(number string) string {
	if g.elsewhere() == "" {
		return g.ShownDialString(number)
	}
	leg := g.Leg(number)
	if leg != noWay {
		leg = WithLegVars(PassHiddenVar+"=${callsign_cid_hidden}", leg)
	}
	return leg
}

// ShownDialString is DialString for people to read: without the way to the
// server that is signed in to the trunk, and what lets a call in there.
func (g *Gateway) ShownDialString(number string) string {
	leg := "sofia/gateway/" + g.GatewayName + "/" + number
	if g.CallerIDInFrom {
		leg = WithLegVars("sip_invite_from_uri=${"+HiddenFromVar+"}", leg)
	}
	return leg
}

// GatewayToXMLParams converts gateway to FreeSWITCH XML params
func (g *Gateway) ToXMLParams() map[string]string {
	params := make(map[string]string)

	if g.Username != "" {
		params["username"] = g.Username
	}
	if g.Password != "" {
		params["password"] = g.Password
	}
	if g.AuthUsername != "" {
		params["auth-username"] = g.AuthUsername
	}
	if g.Realm != "" {
		params["realm"] = g.Realm
	}
	if g.Proxy != "" {
		params["proxy"] = g.Proxy
	}
	if g.RegisterProxy != "" {
		params["register-proxy"] = g.RegisterProxy
	}
	if g.FromUser != "" {
		params["from-user"] = g.FromUser
	}
	if g.FromDomain != "" {
		params["from-domain"] = g.FromDomain
	}
	if g.Extension != "" {
		params["extension"] = g.Extension
	}
	if g.Transport != "" {
		params["register-transport"] = g.Transport
	}
	if g.Register {
		params["register"] = "true"
	} else {
		params["register"] = "false"
	}
	if g.ExpireSeconds > 0 {
		params["expire-seconds"] = string(rune(g.ExpireSeconds))
	}
	if g.RetrySeconds > 0 {
		params["retry-seconds"] = string(rune(g.RetrySeconds))
	}
	if g.CallerIDInFrom {
		params["caller-id-in-from"] = "true"
	}
	if g.Ping != "" {
		params["ping"] = g.Ping
	}
	if g.ContactParams != "" {
		params["contact-params"] = g.ContactParams
	}
	if g.Context != "" {
		params["context"] = g.Context
	}

	return params
}
