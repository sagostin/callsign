package handlers

import (
	"testing"

	"callsign/models"
)

func TestCheckCallTarget(t *testing.T) {
	const domain = "pbx.test"
	allowed := [][2]string{
		{"bridge", "user/1000"},
		{"bridge", "user/1001@${domain_name},user/1002@pbx.test"},
		{"bridge", "{ignore_early_media=true,originate_timeout=20}[leg_timeout=10,leg_delay_start=2]user/1001@pbx.test|[leg_timeout=5]user/1002@pbx.test"},
		{"bridge", "group/sales@${domain_name}"},
		{"bridge", "loopback/+15125550100/${domain_name}/XML"},
		{"transfer", "+15125550100 XML ${domain_name}"},
		{"transfer", "-bleg 1001 XML pbx.test"},
		{"conference", "3000@default+1234+flags{mute|moderator}"},
		{"limit", "hash myqueue calls 5"},
		{"set", "transfer_ringback=${us-ring}"},
		{"set", "toll_allow=local"}, // tenant admins set call permissions anyway
		{"set", "customer=${caller_id_number}"},
		{"export", "nolocal:sip_h_X-Account=12"},
		{"unset", "customer"},
	}
	for _, a := range allowed {
		if err := checkDialplanAction(a[0], a[1], domain); err != nil {
			t.Errorf("%s %q refused: %v", a[0], a[1], err)
		}
	}
	refused := [][2]string{
		{"bridge", ""},
		{"bridge", "sofia/gateway/carrier/+19005550100"},
		{"bridge", "Sofia/Gateway/carrier/+19005550100"},
		{"bridge", "sofia/external/+19005550100@sip.carrier.com"},
		{"bridge", "user/1001@pbx.test,sofia/gateway/carrier/1"},
		{"bridge", "user/1001@pbx.test|sofia/gateway/carrier/1"},
		{"bridge", "user/1001@pbx.test:_:sofia/gateway/carrier/1"},
		{"bridge", "[leg_timeout=5]sofia/gateway/carrier/1"},
		{"bridge", "[a=b],[leg_timeout=5]user/1001"},
		{"bridge", "<x=y>user/1001@pbx.test"},
		{"bridge", "{sip_route_uri=sip:carrier}user/1001@pbx.test"},
		{"bridge", "[sip_invite_req_uri=sip:1@carrier]user/1001@pbx.test"},
		{"bridge", "{^^;a=b}user/1001"},
		{"bridge", "user/1001@other.tenant"},
		{"bridge", "loopback/1001/other.tenant"},
		{"bridge", "loopback/1001"},
		{"bridge", "loopback/app=bridge:sofia/gateway/c/1/pbx.test/inline"},
		{"bridge", "${x}"},
		{"bridge", "user/${x}@${domain_name}"},
		{"bridge", "error/x"},
		{"transfer", "bridge:sofia/gateway/carrier/1 inline"},
		{"transfer", "'system:touch /tmp/x' inline"},
		{"transfer", "1001 enum"},
		{"transfer", "1001 XML other.tenant"},
		{"transfer", "1001 XML ${x}"},
		{"transfer", "${x} XML pbx.test"},
		{"transfer", ""},
		{"conference", "bridge:room:sofia/gateway/carrier/1"},
		{"conference", "bridge:room@default:user/1001"},
		{"conference", "${x}"},
		{"limit", "hash a b 1 bridge:sofia/gateway/c/1 inline"},
		{"limit", "hash a b 1 1001 XML other.tenant"},
		{"limit", "hash callsign_lines 2 1"},
		{"limit", "hash a ${x} 1"},
		{"set", "callsign_line_max=-1"},
		{"set", "domain_name=other.tenant"},
		{"set", "force_transfer_dialplan=inline"},
		{"set", "transfer_after_bridge=x:inline:y"},
		{"set", "${a}_max=1"},
		{"export", "nolocal:sip_route_uri=sip:carrier"},
		{"unset", "tenant_id"},
	}
	for _, r := range refused {
		if checkDialplanAction(r[0], r[1], domain) == nil {
			t.Errorf("%s %q accepted", r[0], r[1])
		}
	}
}

func TestFillCaptures(t *testing.T) {
	for expr, ok := range map[string]bool{
		`^9(\d+)$`: true, `^(1\d{3})$`: true, `^(\+?1?[2-9]\d{9})$`: true, `^(?:.*)([*#0-9]+)$`: true, `^(a|b)$`: true,
		`^(.*)$`: false, `^(.+)$`: false, `^([^@]+)$`: false, `^(\S+)$`: false, `^((.)1)$`: false, `^(1,2)$`: false, `^(\d+`: false, `^([ -9]+)$`: false, `^${x}$`: false,
	} {
		d := []models.DialplanDetail{{DetailType: "condition", ConditionField: "destination_number", ConditionExpression: expr}}
		got, err := fillCaptures("user/$1@${domain_name}", d)
		if (err == nil) != ok || ok && got != "user/1@${domain_name}" {
			t.Errorf("%s: %q, %v", expr, got, err)
		}
		if _, err := fillCaptures("user/1001", d); err != nil {
			t.Errorf("%s without $1: %v", expr, err)
		}
	}
}

// Feature codes fill their placeholders in before they run.
func TestCustomCodeTargets(t *testing.T) {
	for rows, ok := range map[string]bool{
		"answer\nbridge user/${1}@${domain}": true, "transfer ${1} XML ${domain_name}": true,
		"bridge sofia/gateway/carrier/${1}": false, "bridge ${other}": false,
	} {
		for _, domain := range []string{"pbx.test", ""} { // "" when saving
			if err := models.CheckCustomCommands(rows, domain); (err == nil) != ok {
				t.Errorf("%q for %q: %v", rows, domain, err)
			}
		}
	}
}
