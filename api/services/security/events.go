package security

// FreeSWITCH event handling. Each handler takes a header getter (an
// eventsocket Event's Get) so this package does not depend on the ESL
// library. go-eventsocket re-cases header keys: "network-ip" is read as
// "Network-Ip" and channel variables as "Variable_<name>".

// ESL events the sentry needs: plain names, then CUSTOM subclasses.
var ESLEvents = []string{
	"CHANNEL_HANGUP_COMPLETE",
	"sofia::register",
	"sofia::register_failure",
}

// Header getter, e.g. (*eventsocket.Event).Get.
type Getter func(string) string

// HandleRegisterFailure counts a wrong password, an unknown user or an
// address the extension doesn't allow, in a SIP REGISTER or a call: FreeSWITCH
// fires CUSTOM sofia::register_failure for them all.
func (s *Sentry) HandleRegisterFailure(get Getter) {
	user := get("From-User") // in a call, To is who is called
	if user == "" {
		user = get("To-User")
	}
	s.RecordFailure(Failure{
		IP:        get("Network-Ip"),
		Reason:    "wrong SIP password, user or address",
		Domain:    get("To-Host"),
		User:      user,
		UserAgent: get("User-Agent"),
	})
}

// HandleRegister notes a successful SIP REGISTER, so failures from the same
// IP (another phone behind the same NAT) are not counted while it stays
// registered.
func (s *Sentry) HandleRegister(get Getter) {
	s.trust.NoteRegistered(get("Network-Ip"))
}

// scannerCauses are hangup causes that, for an unauthenticated inbound call,
// mean the caller dialled something that does not exist here: the typical
// SIP scanner pattern of INVITEs to random international numbers.
var scannerCauses = map[string]bool{
	"NO_ROUTE_DESTINATION": true,
	"UNALLOCATED_NUMBER":   true,
}

// HandleHangup counts unauthenticated inbound calls that found no route.
// Calls from trunks are not counted because the provider's gateway hosts and
// ACL entries are trusted, and tenants' trunks are known (SetTenantTrunk).
func (s *Sentry) HandleHangup(get Getter) {
	if !s.cfg.CountUnrouted {
		return
	}
	if get("Call-Direction") != "inbound" || get("Variable_sip_authorized") == "true" {
		return
	}
	ip := get("Variable_sip_network_ip")
	if !scannerCauses[get("Hangup-Cause")] {
		if id := get("Variable_tenant_id"); id != "" && id != "0" {
			s.trust.NoteCaller(ip)
		}
		return
	}
	if s.trust.Caller(ip) { // a carrier, with a number that isn't set up here
		s.trustedSkipped.Add(1)
		return
	}
	if known := s.tenantTrunk.Load(); known != nil && (*known)(ip) {
		return
	}
	s.RecordFailure(Failure{
		IP:        ip,
		Reason:    "unauthenticated call with no route (" + get("Caller-Destination-Number") + ")",
		Domain:    get("Variable_sip_to_host"),
		User:      get("Caller-Caller-Id-Number"),
		UserAgent: get("Variable_sip_user_agent"),
	})
}
