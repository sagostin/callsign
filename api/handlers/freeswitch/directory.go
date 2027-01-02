package freeswitch

import (
	"callsign/models"
	"callsign/services/esl/route"
	"callsign/services/trunks"
	"callsign/services/xmlcache"
	"crypto/md5"
	"encoding/xml"
	"fmt"
	"net"
	"slices"
	"strings"

	log "github.com/sirupsen/logrus"
)

// handleDirectory processes directory section requests (SIP auth, user lookup)
// Per mod_xml_curl documentation, handles these scenarios:
// - purpose=gateways: return gateway definitions for Sofia profiles
// - purpose=network-list: return network list info
// - action=sip_auth: SIP registration/authentication
// - action=message-count: voicemail message count lookup
// - action=reverse-auth-lookup: reverse authentication challenge
// - default (no action/purpose): standard user lookup
func (h *FSHandler) handleDirectory(req *XMLCurlRequest) string {
	log.WithFields(log.Fields{
		"user":    req.User,
		"domain":  req.Domain,
		"action":  req.Action,
		"purpose": req.Purpose,
		"profile": req.SIPProfile,
	}).Debug("Directory request received")

	// Handle different purposes first (higher priority)
	switch req.Purpose {
	case "gateways":
		return h.handleDirectoryGateways(req)
	case "network-list":
		return h.handleDirectoryNetworkList(req)
	}

	// Handle different actions
	switch req.Action {
	case "sip_auth":
		// SIP registration/authentication request
		return h.handleDirectoryUser(req)
	case "message-count":
		// Voicemail message count lookup (from mod_voicemail)
		// Returns same directory format as auth requests
		log.WithField("user", req.User).Debug("Message count lookup for user")
		return h.handleDirectoryUser(req)
	case "reverse-auth-lookup":
		// Reverse authentication lookup
		// Used when FreeSWITCH needs to challenge an incoming request
		log.WithField("user", req.User).Debug("Reverse auth lookup for user")
		return h.handleDirectoryUser(req)
	default:
		// Default: standard user lookup (no action means auth request)
		return h.handleDirectoryUser(req)
	}
}

// handleDirectoryUser handles SIP registration/authentication requests
func (h *FSHandler) handleDirectoryUser(req *XMLCurlRequest) string {
	if req.User == "" || req.Domain == "" {
		return ""
	}

	// Check cache first
	cacheKey := xmlcache.DirectoryKey(req.Domain, req.User)
	if cached, ok := h.Cache.Get(cacheKey); ok {
		log.Debugf("Directory cache hit for %s@%s", req.User, req.Domain)
		return cached
	}

	// A phone that asks the wrong server is refused: nothing that rings it
	// would know that it's here.
	if models.DomainElsewhere(h.DB, req.Domain) {
		log.WithFields(log.Fields{"user": req.User, "domain": req.Domain}).Debug("Refused: the tenant is on another server")
		return ""
	}

	// Check if this is a device registration (starts with configurable prefix, default "d_")
	if strings.HasPrefix(req.User, "d_") || strings.HasPrefix(req.User, "dev_") {
		xml := h.handleDeviceRegistration(req)
		if xml != "" {
			h.Cache.Set(cacheKey, xml, CacheTTL.Directory)
			return xml
		}
	}

	// Check if this is an app or web client registration
	if strings.HasPrefix(req.User, "app_") || strings.HasPrefix(req.User, "web_") {
		xml := h.handleClientRegistration(req)
		if xml != "" {
			h.Cache.Set(cacheKey, xml, CacheTTL.Directory)
			return xml
		}
	}

	// Query extension from database
	var ext models.Extension
	result := h.DB.Where(
		"(extension = ? OR number_alias = ?) AND domain = ? AND enabled = ?",
		req.User, req.User, req.Domain, true,
	).First(&ext)

	if result.Error != nil {
		log.Debugf("Extension not found: %s@%s", req.User, req.Domain)
		return ""
	}

	// Build XML response
	xml := h.buildDirectoryXML(&ext, req)

	// Cache the result
	h.Cache.Set(cacheKey, xml, CacheTTL.Directory)

	return xml
}

// handleDeviceRegistration handles device SIP registration (with prefix like d_)
func (h *FSHandler) handleDeviceRegistration(req *XMLCurlRequest) string {
	// Look up device by registration user
	var device models.Device
	if err := h.DB.Where("registration_user = ? AND enabled = ?", req.User, true).
		Preload("Tenant").
		First(&device).Error; err != nil {
		log.Debugf("Device not found for registration: %s@%s", req.User, req.Domain)
		return ""
	}

	// Verify domain matches tenant
	var tenant models.Tenant
	h.DB.First(&tenant, device.TenantID)
	if tenant.Domain != req.Domain {
		log.Warnf("Device registration domain mismatch: %s vs %s", req.Domain, tenant.Domain)
		return ""
	}

	// Build device directory XML
	return h.buildDeviceDirectoryXML(&device, req)
}

// buildDeviceDirectoryXML generates directory XML for a device registration
func (h *FSHandler) buildDeviceDirectoryXML(device *models.Device, req *XMLCurlRequest) string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="directory">`)
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`    <domain name="%s">`, xmlEscape(req.Domain)))
	b.WriteString("\n")

	b.WriteString(`      <groups>`)
	b.WriteString("\n")
	b.WriteString(`        <group name="devices">`)
	b.WriteString("\n")
	b.WriteString(`          <users>`)
	b.WriteString("\n")

	// Device user entry
	b.WriteString(fmt.Sprintf(`            <user id="%s">`, xmlEscape(device.RegistrationUser)))
	b.WriteString("\n")

	// Params
	b.WriteString(`              <params>`)
	b.WriteString("\n")

	// A1 hash for auth
	a1Hash := generateA1Hash(device.RegistrationUser, req.Domain, device.RegistrationPass)
	b.WriteString(fmt.Sprintf(`                <param name="a1-hash" value="%s"/>`, a1Hash))
	b.WriteString("\n")
	ext, extErr := models.DevicePrimaryExtension(h.DB, device)
	if extErr == nil {
		h.writeAllowedAddresses(&b, ext)
	}

	b.WriteString(`              </params>`)
	b.WriteString("\n")

	// Variables
	b.WriteString(`              <variables>`)
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`                <variable name="device_uuid" value="%s"/>`, device.UUID.String()))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`                <variable name="device_mac" value="%s"/>`, xmlEscape(device.MAC)))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`                <variable name="device_type" value="%s"/>`, string(device.DeviceType)))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`                <variable name="user_context" value="%s"/>`, xmlEscape(req.Domain)))
	b.WriteString("\n")

	// Mark as device endpoint
	b.WriteString(`                <variable name="is_device" value="true"/>`)
	b.WriteString("\n")

	// A device that registers with its own credentials calls out as the
	// extension on its first line (or, with no lines, its owner's extension).
	if extErr == nil {
		b.WriteString(fmt.Sprintf(`                <variable name="linked_extension" value="%s"/>`, xmlEscape(ext.Extension)))
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`                <variable name="linked_extension_uuid" value="%s"/>`, ext.UUID.String()))
		b.WriteString("\n")
		h.writeTollAllow(&b, ext)
		writeFaxLine(&b, ext)
		b.WriteString(fmt.Sprintf(`                <variable name="effective_caller_id_name" value="%s"/>`, xmlEscape(internalCallerName(ext))))
		b.WriteString("\n")
		// It signs in as d_<mac>, so without this it would call out as that.
		b.WriteString(fmt.Sprintf(`                <variable name="effective_caller_id_number" value="%s"/>`, xmlEscape(internalCallerNumber(ext))))
		b.WriteString("\n")
		h.writeCallerIDs(&b, ext)
		h.writeInCallCodes(&b, ext, req.Domain)
	} else {
		// Unassigned device — no outbound calling
		b.WriteString(`                <variable name="toll_allow" value="` + models.TollNone + `"/>`)
		b.WriteString("\n")
		b.WriteString(`                <variable name="unassigned_device" value="true"/>`)
		b.WriteString("\n")
	}

	b.WriteString(`              </variables>`)
	b.WriteString("\n")

	b.WriteString(`            </user>`)
	b.WriteString("\n")
	b.WriteString(`          </users>`)
	b.WriteString("\n")
	b.WriteString(`        </group>`)
	b.WriteString("\n")
	b.WriteString(`      </groups>`)
	b.WriteString("\n")
	b.WriteString(`    </domain>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	return b.String()
}

// handleClientRegistration handles app/web client SIP registration
func (h *FSHandler) handleClientRegistration(req *XMLCurlRequest) string {
	// Look up client registration by registration user
	var reg models.ClientRegistration
	if err := h.DB.Where("registration_user = ? AND enabled = ?", req.User, true).
		First(&reg).Error; err != nil {
		log.Debugf("Client registration not found: %s@%s", req.User, req.Domain)
		return ""
	}

	// Verify domain matches tenant
	var tenant models.Tenant
	h.DB.First(&tenant, reg.TenantID)
	if tenant.Domain != req.Domain {
		log.Warnf("Client registration domain mismatch: %s vs %s", req.Domain, tenant.Domain)
		return ""
	}

	// Softphones and apps need the tenant's softphone module, and the
	// extension they sign in as must allow them.
	if !models.ModuleEnabled(h.DB, reg.TenantID, models.ModuleSoftphone) {
		log.Debugf("Client registration refused, softphone module off: %s@%s", req.User, req.Domain)
		return ""
	}
	if reg.ExtensionID != nil {
		var ext models.Extension
		if err := h.DB.Where("id = ? AND tenant_id = ? AND enabled = ?", *reg.ExtensionID, reg.TenantID, true).
			First(&ext).Error; err != nil || !models.SoftphoneAllowed(h.DB, &ext) {
			log.Debugf("Client registration refused for extension: %s@%s", req.User, req.Domain)
			return ""
		}
	}

	// Build the directory XML for this client
	return h.buildClientDirectoryXML(&reg, req)
}

// buildClientDirectoryXML generates directory XML for an app/web client registration
func (h *FSHandler) buildClientDirectoryXML(reg *models.ClientRegistration, req *XMLCurlRequest) string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="directory">`)
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`    <domain name="%s">`, xmlEscape(req.Domain)))
	b.WriteString("\n")

	groupName := "clients"
	if reg.EndpointType == models.EndpointTypeWebClient {
		groupName = "web_clients"
	}

	b.WriteString(`      <groups>`)
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`        <group name="%s">`, groupName))
	b.WriteString("\n")
	b.WriteString(`          <users>`)
	b.WriteString("\n")

	// Client user entry
	b.WriteString(fmt.Sprintf(`            <user id="%s">`, xmlEscape(reg.RegistrationUser)))
	b.WriteString("\n")

	// Params
	b.WriteString(`              <params>`)
	b.WriteString("\n")

	// A1 hash for auth
	a1Hash := generateA1Hash(reg.RegistrationUser, req.Domain, reg.RegistrationPass)
	b.WriteString(fmt.Sprintf(`                <param name="a1-hash" value="%s"/>`, a1Hash))
	b.WriteString("\n")

	b.WriteString(`              </params>`)
	b.WriteString("\n")

	// Variables
	b.WriteString(`              <variables>`)
	b.WriteString("\n")

	b.WriteString(fmt.Sprintf(`                <variable name="registration_uuid" value="%s"/>`, reg.UUID.String()))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`                <variable name="endpoint_type" value="%s"/>`, string(reg.EndpointType)))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`                <variable name="user_context" value="%s"/>`, xmlEscape(req.Domain)))
	b.WriteString("\n")
	b.WriteString(`                <variable name="is_device" value="true"/>`)
	b.WriteString("\n")

	if reg.InstanceID != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="instance_id" value="%s"/>`, xmlEscape(reg.InstanceID)))
		b.WriteString("\n")
	}

	// WebRTC NAT traversal settings
	if reg.WebRTC {
		b.WriteString(`                <variable name="sip-force-contact" value="NDLB-connectile-dysfunction"/>`)
		b.WriteString("\n")
		b.WriteString(`                <variable name="media_webrtc" value="true"/>`)
		b.WriteString("\n")
		b.WriteString(`                <variable name="rtcp_mux" value="true"/>`)
		b.WriteString("\n")
		b.WriteString(`                <variable name="sip_enable_soa" value="false"/>`)
		b.WriteString("\n")
	}

	// If linked to an extension, inherit outbound permissions
	if reg.ExtensionID != nil {
		var ext models.Extension
		if err := h.DB.First(&ext, *reg.ExtensionID).Error; err == nil {
			b.WriteString(fmt.Sprintf(`                <variable name="linked_extension" value="%s"/>`, xmlEscape(ext.Extension)))
			b.WriteString("\n")
			b.WriteString(fmt.Sprintf(`                <variable name="linked_extension_uuid" value="%s"/>`, ext.UUID.String()))
			b.WriteString("\n")
			h.writeTollAllow(&b, &ext)
			b.WriteString(fmt.Sprintf(`                <variable name="effective_caller_id_name" value="%s"/>`, xmlEscape(internalCallerName(&ext))))
			b.WriteString("\n")
			// It signs in under its own name, so without this it would call out as that.
			b.WriteString(fmt.Sprintf(`                <variable name="effective_caller_id_number" value="%s"/>`, xmlEscape(internalCallerNumber(&ext))))
			b.WriteString("\n")
			h.writeCallerIDs(&b, &ext)
			h.writeInCallCodes(&b, &ext, req.Domain)
		}
	} else {
		// Unassigned — no outbound calling
		b.WriteString(`                <variable name="toll_allow" value="` + models.TollNone + `"/>`)
		b.WriteString("\n")
		b.WriteString(`                <variable name="unassigned_device" value="true"/>`)
		b.WriteString("\n")
	}

	b.WriteString(`              </variables>`)
	b.WriteString("\n")
	b.WriteString(`            </user>`)
	b.WriteString("\n")
	b.WriteString(`          </users>`)
	b.WriteString("\n")
	b.WriteString(`        </group>`)
	b.WriteString("\n")
	b.WriteString(`      </groups>`)
	b.WriteString("\n")
	b.WriteString(`    </domain>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	return b.String()
}

// writeAllowedAddresses limits where a phone of ext may sign in and call from.
func (h *FSHandler) writeAllowedAddresses(b *strings.Builder, ext *models.Extension) {
	if acl := models.AddressACL(models.WithProfile(h.DB, ext).AllowedAddresses); acl != "" {
		b.WriteString(fmt.Sprintf(`                <param name="auth-acl" value="%s"/>`, xmlEscape(acl)))
		b.WriteString("\n")
	}
}

// buildDirectoryXML generates the directory XML for an extension
func (h *FSHandler) buildDirectoryXML(ext *models.Extension, req *XMLCurlRequest) string {
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="directory">`)
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`    <domain name="%s">`, xmlEscape(req.Domain)))
	b.WriteString("\n")

	// Domain params
	b.WriteString(`      <params>`)
	b.WriteString("\n")
	dialString := fmt.Sprintf("{presence_id=${dialed_user}@${dialed_domain}}${sofia_contact(${dialed_user}@${dialed_domain})}")
	b.WriteString(fmt.Sprintf(`        <param name="dial-string" value="%s"/>`, xmlEscape(dialString)))
	b.WriteString("\n")
	b.WriteString(`      </params>`)
	b.WriteString("\n")

	// User groups
	b.WriteString(`      <groups>`)
	b.WriteString("\n")
	b.WriteString(`        <group name="default">`)
	b.WriteString("\n")
	b.WriteString(`          <users>`)
	b.WriteString("\n")

	// User entry with cacheable attribute for FreeSWITCH caching
	alias := strings.TrimSpace(ext.NumberAlias)
	if alias == ext.Extension {
		alias = ""
	}
	if alias != "" {
		b.WriteString(fmt.Sprintf(`            <user id="%s" number-alias="%s" cacheable="60000">`, xmlEscape(ext.Extension), xmlEscape(alias)))
	} else {
		b.WriteString(fmt.Sprintf(`            <user id="%s" cacheable="60000">`, xmlEscape(ext.Extension)))
	}
	b.WriteString("\n")

	// User params
	b.WriteString(`              <params>`)
	b.WriteString("\n")

	// Use a1-hash for secure password transmission. The digest is over the
	// user name the phone signs in with, so a phone using the number alias
	// needs the hash of the alias.
	authUser := ext.Extension
	if alias != "" && req.User == alias {
		authUser = alias
	}
	a1Hash := generateA1Hash(authUser, req.Domain, ext.Password)
	b.WriteString(fmt.Sprintf(`                <param name="a1-hash" value="%s"/>`, a1Hash))
	b.WriteString("\n")

	// Ring every endpoint the extension has (devices with a line for it,
	// softphones, apps, phones registered as its number alias), not only
	// phones registered as the extension itself.
	endpoints, err := models.ExtensionEndpoints(h.DB, ext)
	if err == nil && alias != "" {
		endpoints = append(endpoints, models.Endpoint{RegistrationUser: alias, Kind: models.EndpointKindDesk, Label: "number alias"})
	}
	if err != nil {
		log.Warnf("Endpoints for %s@%s: %v", ext.Extension, req.Domain, err)
	} else if inCall := models.LegVars(h.DB, ext, req.Domain); len(endpoints) > 0 || len(inCall) > 0 {
		b.WriteString(fmt.Sprintf(`                <param name="dial-string" value="%s"/>`,
			xmlEscape(models.ExtensionDialString(ext.Extension, req.Domain, endpoints, inCall...))))
		b.WriteString("\n")
	}

	// Voicemail settings
	if on, _ := models.VoicemailOn(h.DB, ext); on {
		b.WriteString(`                <param name="vm-enabled" value="true"/>`)
		b.WriteString("\n")
	}

	// MWI account — default to extension@domain for voicemail lamp support
	mwiAccount := ext.MWIAccount
	if mwiAccount == "" {
		mwiAccount = ext.Extension + "@" + req.Domain
	}
	b.WriteString(fmt.Sprintf(`                <param name="MWI-Account" value="%s"/>`, xmlEscape(mwiAccount)))
	b.WriteString("\n")

	h.writeAllowedAddresses(&b, ext)

	// How many phones may be signed in with its password
	if n := models.ExtensionLimit(models.WithProfile(h.DB, ext).MaxPhones); n > 0 {
		b.WriteString(fmt.Sprintf(`                <param name="max-registrations-per-extension" value="%d"/>`, n))
		b.WriteString("\n")
	}

	b.WriteString(`              </params>`)
	b.WriteString("\n")

	// User variables
	b.WriteString(`              <variables>`)
	b.WriteString("\n")

	// Extension/user info
	b.WriteString(fmt.Sprintf(`                <variable name="extension_uuid" value="%s"/>`, ext.UUID.String()))
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`                <variable name="extension" value="%s"/>`, xmlEscape(ext.Extension)))
	b.WriteString("\n")

	// Context
	userContext := ext.UserContext
	if userContext == "" {
		userContext = req.Domain
	}
	b.WriteString(fmt.Sprintf(`                <variable name="user_context" value="%s"/>`, xmlEscape(userContext)))
	b.WriteString("\n")

	// Caller ID
	if ext.EffectiveCallerIDName != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="effective_caller_id_name" value="%s"/>`, xmlEscape(ext.EffectiveCallerIDName)))
		b.WriteString("\n")
	}
	if ext.EffectiveCallerIDNumber != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="effective_caller_id_number" value="%s"/>`, xmlEscape(ext.EffectiveCallerIDNumber)))
		b.WriteString("\n")
	}
	h.writeCallerIDs(&b, ext)

	// Call settings
	b.WriteString(fmt.Sprintf(`                <variable name="call_timeout" value="%d"/>`, models.RingTimeout(h.DB, ext)))
	b.WriteString("\n")

	h.writeTollAllow(&b, ext)
	writeFaxLine(&b, ext)

	// Hold music; without one, the SIP profile's (the server's) plays.
	if holdMusic := models.HoldMusic(h.DB, ext.TenantID, ext); holdMusic != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="hold_music" value="%s"/>`, xmlEscape(holdMusic)))
		b.WriteString("\n")
	}

	// The language of prompts this phone hears
	for _, v := range models.LanguageVars(ext.TenantID, models.Language(h.DB, ext.TenantID, ext)) {
		b.WriteString(fmt.Sprintf(`                <variable name="%s" value="%s"/>`, v[0], xmlEscape(v[1])))
		b.WriteString("\n")
	}

	// Call groups
	groups := models.WithProfile(h.DB, ext)
	if groups.CallGroup != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="call_group" value="%s"/>`, xmlEscape(groups.CallGroup)))
		b.WriteString("\n")
	}
	if groups.PickupGroup != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="pickup_group" value="%s"/>`, xmlEscape(groups.PickupGroup)))
		b.WriteString("\n")
	}

	// SIP/NAT settings
	if ext.SIPForceContact != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="sip-force-contact" value="%s"/>`, xmlEscape(ext.SIPForceContact)))
		b.WriteString("\n")
	}
	if ext.SIPForceExpires > 0 {
		b.WriteString(fmt.Sprintf(`                <variable name="sip-force-expires" value="%d"/>`, ext.SIPForceExpires))
		b.WriteString("\n")
	}

	// Call forwarding, as far as its profile leaves it to the extension
	own := models.WithLocks(h.DB, ext)
	if own.ForwardAllEnabled {
		b.WriteString(`                <variable name="forward_all_enabled" value="true"/>`)
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`                <variable name="forward_all_destination" value="%s"/>`, xmlEscape(own.ForwardAllDestination)))
		b.WriteString("\n")
	}
	if to, _ := own.OwnForward(models.RuleOnPhone); to != "" {
		b.WriteString(`                <variable name="forward_busy_enabled" value="true"/>`)
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`                <variable name="forward_busy_destination" value="%s"/>`, xmlEscape(to)))
		b.WriteString("\n")
	}
	if to, _ := own.OwnForward(models.RuleNoAnswer); to != "" {
		b.WriteString(`                <variable name="forward_no_answer_enabled" value="true"/>`)
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`                <variable name="forward_no_answer_destination" value="%s"/>`, xmlEscape(to)))
		b.WriteString("\n")
	}
	if to, _ := own.OwnForward(models.RuleUnavailable); to != "" {
		b.WriteString(`                <variable name="forward_user_not_registered_enabled" value="true"/>`)
		b.WriteString("\n")
		b.WriteString(fmt.Sprintf(`                <variable name="forward_user_not_registered_destination" value="%s"/>`, xmlEscape(to)))
		b.WriteString("\n")
	}

	// DND
	if ext.DoNotDisturb {
		b.WriteString(`                <variable name="do_not_disturb" value="true"/>`)
		b.WriteString("\n")
	}

	// Follow me
	if own.FollowMeEnabled {
		b.WriteString(`                <variable name="follow_me_enabled" value="true"/>`)
		b.WriteString("\n")
	}

	// Recording (an extension profile's permission wins)
	rec := models.EffectivePermissionsOf(h.DB, ext)
	if rec.RecordInbound {
		b.WriteString(`                <variable name="record_inbound" value="true"/>`)
		b.WriteString("\n")
	}
	if rec.RecordOutbound {
		b.WriteString(`                <variable name="record_outbound" value="true"/>`)
		b.WriteString("\n")
	}

	// Account code
	if code := models.WithProfile(h.DB, ext).AccountCode; code != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="accountcode" value="%s"/>`, xmlEscape(code)))
		b.WriteString("\n")
	}

	// Directory info
	directoryFullName := ""
	if ext.DirectoryFirstName != "" {
		directoryFullName = ext.DirectoryFirstName
		if ext.DirectoryLastName != "" {
			directoryFullName += " " + ext.DirectoryLastName
		}
	}
	if directoryFullName != "" {
		b.WriteString(fmt.Sprintf(`                <variable name="directory_full_name" value="%s"/>`, xmlEscape(directoryFullName)))
		b.WriteString("\n")
	}
	if ext.DirectoryVisible {
		b.WriteString(`                <variable name="directory-visible" value="true"/>`)
		b.WriteString("\n")
	}
	if ext.DirectoryExtenVisible {
		b.WriteString(`                <variable name="directory-exten-visible" value="true"/>`)
		b.WriteString("\n")
	}

	h.writeInCallCodes(&b, ext, req.Domain)

	// Standard export vars
	b.WriteString(`                <variable name="record_stereo" value="true"/>`)
	b.WriteString("\n")
	b.WriteString(`                <variable name="transfer_fallback_extension" value="operator"/>`)
	b.WriteString("\n")
	b.WriteString(`                <variable name="export_vars" value="domain_name,domain_uuid"/>`)
	b.WriteString("\n")

	b.WriteString(`              </variables>`)
	b.WriteString("\n")
	b.WriteString(`            </user>`)
	b.WriteString("\n")
	b.WriteString(`          </users>`)
	b.WriteString("\n")
	b.WriteString(`        </group>`)
	b.WriteString("\n")
	b.WriteString(`      </groups>`)
	b.WriteString("\n")
	b.WriteString(`    </domain>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	return b.String()
}

// handleDirectoryGateways returns gateway directory info when purpose=gateways
// This is called when Sofia profiles have parse=true on their domain definitions
// Request includes: purpose=gateways, profile={profile_name}
func (h *FSHandler) handleDirectoryGateways(req *XMLCurlRequest) string {
	profileName := req.Profile
	if profileName == "" {
		profileName = req.SIPProfile
	}
	if profileName == "" {
		log.Debug("Gateway request missing profile name")
		return ""
	}

	log.WithFields(log.Fields{
		"profile": profileName,
		"domain":  req.Domain,
	}).Debug("Gateway directory request")

	// Query gateways for this profile
	var gateways []models.Gateway
	result := models.LiveTrunks(h.DB).Where("profile_name = ?", profileName).Find(&gateways)
	gateways = slices.DeleteFunc(gateways, func(g models.Gateway) bool {
		_, usable := h.Trunks.Problem(g.ID)
		return !usable
	})
	if result.Error != nil || len(gateways) == 0 {
		log.WithField("profile", profileName).Debug("No gateways found for profile")
		// Return empty but valid response
		return h.withTenantDomains(h.buildEmptyDirectoryResponse(req.Domain), req.Domain)
	}

	// Build gateway directory XML
	var b strings.Builder

	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="directory">`)
	b.WriteString("\n")

	// Use domain from request or default to "all"
	domain := req.Domain
	if domain == "" {
		domain = "all"
	}

	b.WriteString(fmt.Sprintf(`    <domain name="%s">`, xmlEscape(domain)))
	b.WriteString("\n")
	b.WriteString(`      <params>`)
	b.WriteString("\n")
	b.WriteString(`        <param name="dial-string" value="{presence_id=${dialed_user}@${dialed_domain}}${sofia_contact(${dialed_user}@${dialed_domain})}"/>`)
	b.WriteString("\n")
	b.WriteString(`      </params>`)
	b.WriteString("\n")

	// User entry with gateways
	b.WriteString(`      <user id="default">`)
	b.WriteString("\n")
	b.WriteString(`        <gateways>`)
	b.WriteString("\n")

	for _, gw := range gateways {
		if gw.ByTenant {
			// A context decides what a call may reach; the number called is
			// in To when the carrier calls the address the trunk registered.
			gw.Context, gw.Extension, gw.RegisterProxy = "public", "auto_to_user", ""
		} else if gw.Register && gw.Extension == "" {
			gw.Extension = "auto_to_user" // or it would be the username
		}
		b.WriteString(fmt.Sprintf(`          <gateway name="%s">`, xmlEscape(gw.GatewayName)))
		b.WriteString("\n")

		// Gateway params
		if gw.Username != "" {
			b.WriteString(fmt.Sprintf(`            <param name="username" value="%s"/>`, xmlEscape(gw.Username)))
			b.WriteString("\n")
		}
		if gw.Password != "" {
			b.WriteString(fmt.Sprintf(`            <param name="password" value="%s"/>`, xmlEscape(gw.Password)))
			b.WriteString("\n")
		}
		if gw.AuthUsername != "" {
			b.WriteString(fmt.Sprintf(`            <param name="auth-username" value="%s"/>`, xmlEscape(gw.AuthUsername)))
			b.WriteString("\n")
		}
		if gw.Realm == "" && gw.Username != "" {
			// The switch answers a carrier's challenge only for the realm it
			// expects, by default the whole proxy. No realm has a port in it.
			gw.Realm = trunks.Host(gw.Proxy)
		}
		if gw.Username != "" && !gw.OutboundOnly && !onThisServer(trunks.Host(gw.Proxy)) {
			// It also answers only the trunk's own address, and mistakes that
			// when the proxy has a port or stands for several. The list calls
			// come in by has them all.
			b.WriteString(`            <param name="gw-auth-acl" value="` + trunks.ProvidersACL + `"/>` + "\n")
		}
		if gw.Realm != "" {
			b.WriteString(fmt.Sprintf(`            <param name="realm" value="%s"/>`, xmlEscape(gw.Realm)))
			b.WriteString("\n")
		}
		if gw.Proxy != "" {
			b.WriteString(fmt.Sprintf(`            <param name="proxy" value="%s"/>`, xmlEscape(gw.Proxy)))
			b.WriteString("\n")
		}
		if gw.RegisterProxy != "" {
			b.WriteString(fmt.Sprintf(`            <param name="register-proxy" value="%s"/>`, xmlEscape(gw.RegisterProxy)))
			b.WriteString("\n")
		}
		if gw.FromUser != "" {
			b.WriteString(fmt.Sprintf(`            <param name="from-user" value="%s"/>`, xmlEscape(gw.FromUser)))
			b.WriteString("\n")
		}
		if gw.FromDomain != "" {
			b.WriteString(fmt.Sprintf(`            <param name="from-domain" value="%s"/>`, xmlEscape(gw.FromDomain)))
			b.WriteString("\n")
		}
		if gw.Extension != "" {
			b.WriteString(fmt.Sprintf(`            <param name="extension" value="%s"/>`, xmlEscape(gw.Extension)))
			b.WriteString("\n")
		}
		if gw.Transport != "" {
			b.WriteString(fmt.Sprintf(`            <param name="register-transport" value="%s"/>`, xmlEscape(gw.Transport)))
			b.WriteString("\n")
		}
		if gw.Register {
			b.WriteString(`            <param name="register" value="true"/>`)
		} else {
			b.WriteString(`            <param name="register" value="false"/>`)
		}
		b.WriteString("\n")
		if gw.ExpireSeconds > 0 {
			b.WriteString(fmt.Sprintf(`            <param name="expire-seconds" value="%d"/>`, gw.ExpireSeconds))
			b.WriteString("\n")
		}
		if gw.RetrySeconds > 0 {
			b.WriteString(fmt.Sprintf(`            <param name="retry-seconds" value="%d"/>`, gw.RetrySeconds))
			b.WriteString("\n")
		}
		if gw.Ping != "" {
			b.WriteString(fmt.Sprintf(`            <param name="ping" value="%s"/>`, xmlEscape(gw.Ping)))
			b.WriteString("\n")
		}
		if gw.Context != "" {
			b.WriteString(fmt.Sprintf(`            <param name="context" value="%s"/>`, xmlEscape(gw.Context)))
			b.WriteString("\n")
		}
		if gw.CallerIDInFrom {
			b.WriteString(`            <param name="caller-id-in-from" value="true"/>`)
			b.WriteString("\n")
		}
		if len(gw.SIPHeaders) > 0 {
			b.WriteString("            <variables>\n")
			for _, sh := range gw.SIPHeaders {
				fmt.Fprintf(&b, "              <variable name=\"sip_h_%s\" value=\"%s\" direction=\"outbound\"/>\n", xmlEscape(sh.Name), xmlEscape(sh.Value))
			}
			b.WriteString("            </variables>\n")
		}

		b.WriteString(`          </gateway>`)
		b.WriteString("\n")
	}

	b.WriteString(`        </gateways>`)
	b.WriteString("\n")
	b.WriteString(`      </user>`)
	b.WriteString("\n")
	b.WriteString(`    </domain>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)

	log.WithFields(log.Fields{
		"profile":       profileName,
		"gateway_count": len(gateways),
	}).Debug("Gateway directory response generated")

	return h.withTenantDomains(b.String(), domain)
}

// onThisServer reports a trunk to a program next to the switch. The list of
// trunks' addresses never has those.
func onThisServer(host string) bool {
	ip := net.ParseIP(host)
	return host == "localhost" || ip != nil && ip.IsLoopback()
}

// withTenantDomains adds every enabled tenant's domain to a purpose=gateways
// answer. Sofia reads this list for a profile's <domain name="all">: with
// alias="true" (the internal profile) each domain becomes an alias of the
// profile. Without them, presence for user@tenant.domain found no profile's
// subscriptions, so BLF lamps never changed. The domains carry no gateways,
// so none is loaded twice.
func (h *FSHandler) withTenantDomains(doc, have string) string {
	var tenants []models.Tenant
	models.Here(h.DB, "id").Select("domain").Where("enabled = ? AND domain <> ''", true).Order("domain").Find(&tenants)
	var b strings.Builder
	for _, t := range tenants {
		if strings.EqualFold(t.Domain, have) {
			continue
		}
		b.WriteString(fmt.Sprintf("    <domain name=\"%s\">\n      <user id=\"default\"/>\n    </domain>\n", xmlEscape(t.Domain)))
	}
	if b.Len() == 0 {
		return doc
	}
	i := strings.LastIndex(doc, "  </section>")
	if i < 0 {
		return doc
	}
	return doc[:i] + b.String() + doc[i:]
}

// buildEmptyDirectoryResponse returns a valid but empty directory response
func (h *FSHandler) buildEmptyDirectoryResponse(domain string) string {
	if domain == "" {
		domain = "all"
	}
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8" standalone="no"?>`)
	b.WriteString("\n")
	b.WriteString(`<document type="freeswitch/xml">`)
	b.WriteString("\n")
	b.WriteString(`  <section name="directory">`)
	b.WriteString("\n")
	b.WriteString(fmt.Sprintf(`    <domain name="%s">`, xmlEscape(domain)))
	b.WriteString("\n")
	b.WriteString(`      <user id="default"/>`)
	b.WriteString("\n")
	b.WriteString(`    </domain>`)
	b.WriteString("\n")
	b.WriteString(`  </section>`)
	b.WriteString("\n")
	b.WriteString(`</document>`)
	return b.String()
}

// handleDirectoryNetworkList returns network list info
func (h *FSHandler) handleDirectoryNetworkList(req *XMLCurlRequest) string {
	// For now, return not found
	return ""
}

// generateA1Hash creates MD5 hash of user:realm:password for secure SIP auth
func generateA1Hash(user, realm, password string) string {
	data := user + ":" + realm + ":" + password
	return fmt.Sprintf("%x", md5.Sum([]byte(data)))
}

// xmlEscape escapes special XML characters
func xmlEscape(s string) string {
	return xmlEscapeRaw(models.SafeExpansion(s))
}

// xmlEscapeRaw leaves commands in s that FreeSWITCH would run. Only for
// dialplan actions, which are checked when a tenant saves them
// (dialplan_guard.go).
func xmlEscapeRaw(s string) string {
	var b strings.Builder
	xml.EscapeText(&b, []byte(s))
	return b.String()
}

// writeTollAllow writes the call classes an extension may dial, from its
// profile or its own setting, its tags and its location. Outbound routes
// check them.
func (h *FSHandler) writeTollAllow(b *strings.Builder, ext *models.Extension) {
	p := models.EffectivePermissionsOf(h.DB, ext)
	for _, v := range [][2]string{{"toll_allow", p.TollAllow}, {models.TagsVar, models.JoinTags(p.Tags)},
		{models.LocationVar, models.LocationValue(p.Location)}} {
		if v[1] != "" {
			b.WriteString(fmt.Sprintf(`                <variable name="%s" value="%s"/>`, v[0], xmlEscape(v[1])))
			b.WriteString("\n")
		}
	}
}

// writeInCallCodes lets the calls an extension places use the tenant's
// in-call codes (models.InCallVars) and limit on calls. Legs that ring it get them from its
// dial string.
func (h *FSHandler) writeInCallCodes(b *strings.Builder, ext *models.Extension, domain string) {
	for _, v := range append(models.InCallVars(h.DB, ext, domain), models.CallLimitVars(models.WithProfile(h.DB, ext))...) {
		b.WriteString(fmt.Sprintf(`                <variable name="%s" value="%s"/>`, v[0], xmlEscape(v[1])))
		b.WriteString("\n")
	}
}

// writeFaxLine marks the calls of a fax line (a fax machine on an ATA) with
// its extension, so the outbound routes hand them to the fax module.
func writeFaxLine(b *strings.Builder, ext *models.Extension) {
	if ext.FaxLine {
		b.WriteString(fmt.Sprintf(`                <variable name="%s" value="%s"/>`, route.FaxLineVar, xmlEscape(ext.Extension)))
		b.WriteString("\n")
	}
}

// writeCallerIDs writes the caller IDs an extension presents outside: the
// outbound one (its own or the tenant's fallback) and the emergency
// callback number. The dialplan's caller ID step applies them.
func (h *FSHandler) writeCallerIDs(b *strings.Builder, ext *models.Extension) {
	out := models.OutboundCallerIDOf(h.DB, ext)
	sos := models.EmergencyCallerIDOf(h.DB, ext)
	for _, v := range [][2]string{
		{"outbound_caller_id_name", out.Name}, {"outbound_caller_id_number", out.Number},
		{"emergency_caller_id_name", sos.Name}, {"emergency_caller_id_number", sos.Number},
	} {
		if v[1] != "" {
			b.WriteString(fmt.Sprintf(`                <variable name="%s" value="%s"/>`, v[0], xmlEscape(v[1])))
			b.WriteString("\n")
		}
	}
}

// internalCallerNumber is the number an endpoint signed in under its own
// name (a device's d_<mac>, an app) shows on internal calls: the
// extension's caller ID number, else the extension itself.
func internalCallerNumber(ext *models.Extension) string {
	if ext.EffectiveCallerIDNumber != "" {
		return ext.EffectiveCallerIDNumber
	}
	return ext.Extension
}

// internalCallerName is the name such an endpoint shows: the extension's
// caller ID name, else its number.
func internalCallerName(ext *models.Extension) string {
	if ext.EffectiveCallerIDName != "" {
		return ext.EffectiveCallerIDName
	}
	return ext.Extension
}
