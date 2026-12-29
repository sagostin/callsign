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
		if err := checkDialplanAction(a[0], a[1], domain, 3); err != nil {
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
		if checkDialplanAction(r[0], r[1], domain, 3) == nil {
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
		got, err := fillCaptures("bridge", "user/$1@${domain_name}", d)
		if (err == nil) != ok || ok && got != "user/1@${domain_name}" {
			t.Errorf("%s: %q, %v", expr, got, err)
		}
		if _, err := fillCaptures("bridge", "user/1001", d); err != nil {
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
			if err := models.CheckCustomCommands(rows, domain, 3); (err == nil) != ok {
				t.Errorf("%q for %q: %v", rows, domain, err)
			}
		}
	}
}

// A tenant (3, pbx.test) uses its own files, rooms, lots and queues only.
func TestTenantFilesAndRooms(t *testing.T) {
	const sounds, recs = "/usr/share/freeswitch/sounds/", "/var/lib/freeswitch/recordings/"
	allowed := [][2]string{
		{"playback", "ivr/ivr-welcome.wav"}, {"playback", "${sound_prefix}/ivr/8000/ivr-welcome.wav"},
		{"playback", sounds + "tenants/3/media/greeting/Hello (1).wav"}, {"playback", "${sounds_dir}/tenants/3/a.wav"},
		{"playback", sounds + "music/tenants/3/8000/a.wav"}, {"playback", sounds + "en/us/callie/ivr/8000/a.wav"},
		{"playback", recs + "pbx.test/2026/12/29/a.wav"}, {"playback", "file_string://ivr/a.wav!silence_stream://200!ivr/b.wav"},
		{"endless_playback", "local_stream://default"}, {"endless_playback", "local_stream://tenant_3_jazz"},
		{"playback", "tone_stream://%(300,100,440);loops=2"}, {"gentones", "%(300,100,440)"},
		{"record_session", "${recordings_dir}/${domain_name}/${uuid}.wav"}, {"record_session", recs + "pbx.test/x/a.mp3 600"},
		{"set", "ringback=${uk-ring}"}, {"set", "ringback=%(2000,4000,440,480)"}, {"set", "instant_ringback=true"}, {"set", "hold_music=local_stream://moh"},
		{"conference", "${domain_name}-3000@default"}, {"conference", "standup"},
		{"valet_park", "5900 auto in 5901 5999"}, {"valet_park", "${domain_name}-sales 701"}, {"valet_park", "${domain_name} 701"},
		{"callcenter", "Sales Main@${domain_name}"},
	}
	for _, a := range allowed {
		if err := checkDialplanAction(a[0], a[1], "pbx.test", 3); err != nil {
			t.Errorf("%s %q refused: %v", a[0], a[1], err)
		}
	}
	refused := [][2]string{
		{"playback", ""}, {"playback", recs + "other.test/a.wav"}, {"playback", recs + "pbx.test.other/a.wav"}, {"playback", recs + "pbx.test/../other.test/a.wav"},
		{"playback", sounds + "tenants/4/a.wav"}, {"playback", sounds + "tenants/33/a.wav"}, {"playback", sounds + "/tenants/4/a.wav"}, {"playback", sounds + "music/tenants/4/8000/a.wav"},
		{"playback", "../../../tenants/4/a.wav"}, {"playback", "ivr/a.wav!" + sounds + "tenants/4/a.wav"}, {"playback", "file_string://ivr/a.wav!" + recs + "other.test/a.wav"},
		{"playback", "${x}"}, {"playback", "/etc/passwd"}, {"playback", "/var/lib/freeswitch/storage/voicemail/default/other.test/1001/m.wav"},
		{"playback", "{a=b}" + recs + "other.test/a.wav"}, {"playback", "http://10.0.0.1/a.wav"}, {"playback", "shout://10.0.0.1/a.mp3"}, {"playback", "tone_stream://path=/etc/x"},
		{"gentones", "path=/etc/x"}, {"endless_playback", "local_stream://tenant_4"}, {"endless_playback", "local_stream://tenant_33_jazz"},
		{"record_session", recs + "other.test/a.wav"}, {"record_session", recs + "pbx.test/../other.test/a.wav"}, {"record_session", "/etc/freeswitch/a.wav"},
		{"record_session", recs + "pbx.test/a.xml"}, {"record_session", "a.wav"}, {"record_session", "${record_path}"}, {"record_session", ""},
		{"record_session", recs + "pbx.test/${caller_id_number}.wav"},
		{"set", "sound_prefix=" + sounds + "tenants/4"}, {"set", "ringback=" + sounds + "tenants/4/a.wav"}, {"export", "nolocal:hold_music=" + recs + "other.test/a.wav"},
		{"set", "record_path=/x.wav"}, {"set", "playback_delimiter=#"}, {"bridge", "{ringback=" + sounds + "tenants/4/a.wav}user/1001"},
		{"conference", "other.test-3000@default"}, {"conference", "acme-3000"}, {"conference", "pbx.test-x.test-3000"},
		{"valet_park", "other.test 701"}, {"valet_park", "acme 701"}, {"valet_park", "pbx.testing 701"}, {"valet_park", "${x} 701"},
		{"callcenter", "sales@other.test"}, {"callcenter", "'sales@other.test'"}, {"callcenter", "${x}"},
	}
	for _, r := range refused {
		if checkDialplanAction(r[0], r[1], "pbx.test", 3) == nil {
			t.Errorf("%s %q accepted", r[0], r[1])
		}
	}
	digits := []models.DialplanDetail{{ConditionExpression: `^8(\d+)$`}}
	letters := []models.DialplanDetail{{ConditionExpression: `^8([a-z.-]+)$`}}
	for _, c := range []struct {
		app, data string
		details   []models.DialplanDetail
		ok        bool
	}{
		{"playback", "${sounds_dir}/tenants/3/$1.wav", digits, true}, {"playback", "${sounds_dir}/tenants/$1/a.wav", digits, false},
		{"playback", "$1", letters, false}, {"conference", "$1", digits, true}, {"conference", "$1", letters, false},
		{"set", "ringback=$1", digits, false}, {"set", "customer=$1", letters, true}, {"bridge", "user/$1", letters, true},
	} {
		if _, err := fillCaptures(c.app, c.data, c.details); (err == nil) != c.ok {
			t.Errorf("%s %q: %v", c.app, c.data, err)
		}
	}
	if err := models.ValidateIVRAudio(nil, 3, sounds+"music/tenants/4/8000/a.wav"); err == nil {
		t.Error("an IVR may play another tenant's music")
	}
}
