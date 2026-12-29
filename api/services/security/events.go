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

// HandleRegisterFailure counts a failed SIP REGISTER (wrong password or
// unknown user). Fired by FreeSWITCH as CUSTOM sofia::register_failure.
func (s *Sentry) HandleRegisterFailure(get Getter) {
	s.RecordFailure(Failure{
		IP:        get("Network-Ip"),
		Reason:    "SIP REGISTER auth failure",
		Domain:    get("To-Host"),
		User:      get("To-User"),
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
	if get("Call-Direction") != "inbound" || !scannerCauses[get("Hangup-Cause")] {
		return
	}
	if get("Variable_sip_authorized") == "true" {
		return
	}
	if known := s.tenantTrunk.Load(); known != nil && (*known)(get("Variable_sip_network_ip")) {
		return
	}
	s.RecordFailure(Failure{
		IP:        get("Variable_sip_network_ip"),
		Reason:    "unauthenticated call with no route (" + get("Caller-Destination-Number") + ")",
		Domain:    get("Variable_sip_to_host"),
		User:      get("Caller-Caller-Id-Number"),
		UserAgent: get("Variable_sip_user_agent"),
	})
}
