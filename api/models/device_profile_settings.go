package models

import (
	"fmt"
	"math"
	"regexp"
	"strings"
	"time"

	"gorm.io/gorm"
)

// What a device profile chooses (time zone, language, codecs, ...) reaches a
// phone as the settings its maker's templates read. Every maker names them
// differently, and none takes them all: ProfileSettingsTaken says which a
// template takes.

// profileSettingVars lists, for each maker, the template settings that carry
// each profile field. A template takes a field when it reads one of them.
var profileSettingVars = map[string]map[string][]string{
	"yealink": {
		"timezone":             {"yealink_time_zone"},
		"language":             {"yealink_language_gui"},
		"date_format":          {"yealink_date_format"},
		"time_format":          {"yealink_time_format"},
		"call_waiting_enabled": {"yealink_call_waiting"},
		"default_volume":       {"yealink_force_voice_ring_volume"},
		"supported_codecs":     {"yealink_codec_pcmu_enable"},
		"vad_enabled":          {"yealink_voice_vad", "yealink_vad"},
		"echo_cancellation":    {"yealink_echo_cancellation"},
		"encryption_enabled":   {"yealink_srtp_encryption"},
	},
	"poly": {
		"timezone":             {"polycom_gmt_offset"},
		"date_format":          {"polycom_date_format"},
		"time_format":          {"polycom_24_hour"},
		"call_waiting_enabled": {"polycom_call_waiting"},
		"supported_codecs":     {"polycom_codec_g711mu"},
		"vad_enabled":          {"polycom_vad"},
		"echo_cancellation":    {"polycom_echo_cancellation"},
		"encryption_enabled":   {"polycom_srtp_offer"},
	},
	"grandstream": {
		"timezone":             {"grandstream_custom_time_zone"},
		"language":             {"grandstream_language"},
		"date_format":          {"grandstream_date_format"},
		"time_format":          {"grandstream_time_format"},
		"call_waiting_enabled": {"grandstream_call_waiting"},
		"supported_codecs":     {"grandstream_codec_1"},
		"vad_enabled":          {"grandstream_vad"},
		"echo_cancellation":    {"line_echo_canceller"},
		"encryption_enabled":   {"grandstream_srtp"},
		"t38_enabled":          {"grandstream_fax_mode"},
	},
	"cisco": {
		"timezone":             {"spa_time_zone"},
		"date_format":          {"spa_date_format"},
		"time_format":          {"spa_time_format"},
		"call_waiting_enabled": {"spa_call_waiting"},
		"default_volume":       {"spa_ringer_volume"},
		"supported_codecs":     {"spa_codec_1"},
		"vad_enabled":          {"spa_vad"},
	},
	"snom": {
		"timezone":             {"snom_time_zone"},
		"language":             {"snom_language"},
		"date_format":          {"snom_date_us_format"},
		"time_format":          {"snom_time_24_format"},
		"call_waiting_enabled": {"snom_profile_call_waiting"},
		"default_volume":       {"snom_ringer_volume"},
		"supported_codecs":     {"snom_codec"},
		"encryption_enabled":   {"snom_srtp"},
	},
	"fanvil": {
		"timezone":             {"fanvil_time_zone"},
		"time_format":          {"fanvil_time_display"},
		"call_waiting_enabled": {"fanvil_call_waiting"},
		"supported_codecs":     {"fanvil_codecs"},
		"vad_enabled":          {"fanvil_vad"},
	},
}

var templateSetting = regexp.MustCompile(`\.Settings\.(\w+)`)

func phoneMaker(manufacturer string) string {
	m := strings.ToLower(strings.TrimSpace(manufacturer))
	if m == "polycom" {
		return "poly"
	}
	return m
}

// ProfileSettingsTaken returns the profile fields a template passes on to
// its phones, by their JSON names.
func ProfileSettingsTaken(manufacturer, text string) []string {
	used := map[string]bool{}
	for _, m := range templateSetting.FindAllStringSubmatch(text, -1) {
		used[m[1]] = true
	}
	taken := []string{}
	vars := profileSettingVars[phoneMaker(manufacturer)]
	for _, field := range []string{"timezone", "language", "date_format", "time_format", "call_waiting_enabled", "default_volume",
		"supported_codecs", "vad_enabled", "echo_cancellation", "encryption_enabled", "t38_enabled"} {
		for _, v := range vars[field] {
			if used[v] {
				taken = append(taken, field)
				break
			}
		}
	}
	return taken
}

// addProfileSettings turns a profile's choices into the maker's settings.
// An empty choice leaves the phone's own.
func addProfileSettings(set map[string]string, p *DeviceProfile, manufacturer, text string, now time.Time) {
	maker := phoneMaker(manufacturer)
	if _, known := profileSettingVars[maker]; !known {
		return
	}
	if p.Timezone != "" {
		if loc, err := time.LoadLocation(p.Timezone); err == nil {
			addTimeZone(set, maker, p.Timezone, readClockRule(loc, now))
		}
	}
	h24 := strings.HasPrefix(p.TimeFormat, "24")
	onOff := func(b bool, on, off string) string {
		if b {
			return on
		}
		return off
	}
	volume := "" // the ringer, 1 to 10 here and up to 15 on the phones
	if p.DefaultVolume > 0 {
		volume = fmt.Sprint(int(math.Round(float64(min(p.DefaultVolume, 10)) * 1.5)))
	}
	put := func(key, value string) {
		if value != "" {
			set[key] = value
		}
	}
	date := func(iso, dayFirst, monthFirst string) string {
		return map[string]string{"YYYY-MM-DD": iso, "DD/MM/YYYY": dayFirst, "MM/DD/YYYY": monthFirst}[p.DateFormat]
	}
	clock := func(v24, v12 string) string {
		if p.TimeFormat == "" {
			return ""
		}
		return onOff(h24, v24, v12)
	}
	language := func(names map[string]string) string {
		return names[strings.ToLower(strings.SplitN(p.Language, "-", 2)[0])]
	}
	codecs := profileCodecs(p.SupportedCodecs, maker, text)

	switch maker {
	case "yealink":
		put("yealink_language_gui", language(map[string]string{"en": "English", "es": "Spanish", "fr": "French", "de": "German"}))
		put("yealink_date_format", date("2", "3", "4"))
		put("yealink_time_format", clock("1", "0"))
		put("yealink_call_waiting", onOff(p.CallWaitingEnabled, "1", "0"))
		put("yealink_force_voice_ring_volume", volume)
		put("yealink_voice_vad", onOff(p.VADEnabled, "1", "0"))
		put("yealink_vad", onOff(p.VADEnabled, "1", "0"))
		put("yealink_echo_cancellation", onOff(p.EchoCancellation, "1", "0"))
		if p.EncryptionEnabled {
			// Optional: calls with a phone that can't encrypt still work.
			set["yealink_srtp_encryption"] = "1"
		}
		if len(codecs) > 0 {
			set["yealink_profile_codecs"] = "1"
			for _, c := range []string{"pcmu", "pcma", "g722", "g729", "opus"} {
				at := position(codecs, c)
				set["yealink_codec_"+c+"_enable"] = onOff(at > 0, "true", "false")
				set["yealink_codec_"+c+"_priority"] = fmt.Sprint(at)
			}
		}
	case "poly":
		put("polycom_date_format", date("YYYY/MM/DD", "DD/MM/YYYY", "MM/DD/YYYY"))
		put("polycom_24_hour", clock("1", "0"))
		put("polycom_call_waiting", onOff(p.CallWaitingEnabled, "1", "0"))
		put("polycom_vad", onOff(p.VADEnabled, "1", "0"))
		put("polycom_echo_cancellation", onOff(p.EchoCancellation, "1", "0"))
		if p.EncryptionEnabled {
			set["polycom_srtp_enable"], set["polycom_srtp_offer"] = "1", "1"
		}
		if len(codecs) > 0 {
			set["polycom_profile_codecs"] = "1"
			for name, c := range map[string]string{"g711mu": "pcmu", "g711a": "pcma", "g722": "g722", "g729ab": "g729", "opus": "opus"} {
				set["polycom_codec_"+name] = fmt.Sprint(position(codecs, c)) // 0 turns it off
			}
		}
	case "grandstream":
		put("grandstream_language", language(map[string]string{"en": "en", "es": "es", "fr": "fr", "de": "de"}))
		put("grandstream_date_format", date("0", "2", "1"))
		put("grandstream_time_format", clock("1", "0"))
		// These two turn the feature off.
		put("grandstream_call_waiting", onOff(p.CallWaitingEnabled, "0", "1"))
		put("line_echo_canceller", onOff(p.EchoCancellation, "0", "1"))
		put("grandstream_vad", onOff(p.VADEnabled, "1", "0"))
		if p.EncryptionEnabled {
			set["grandstream_srtp"] = "1"
		}
		set["grandstream_fax_mode"] = onOff(p.T38Enabled, "", "1") // set at all means pass-through
		if len(codecs) > 0 {
			// Seven places, all of which must hold a codec: the last choice fills the rest.
			number := map[string]string{"pcmu": "0", "pcma": "8", "g722": "9", "g729": "18", "opus": "123"}
			for i := 0; i < 7; i++ {
				set[fmt.Sprintf("grandstream_codec_%d", i+1)] = number[codecs[min(i, len(codecs)-1)]]
			}
		}
	case "cisco":
		put("spa_date_format", date("month/day", "day/month", "month/day"))
		put("spa_time_format", clock("24hr", "12hr"))
		put("spa_call_waiting", onOff(p.CallWaitingEnabled, "Yes", "No"))
		put("spa_vad", onOff(p.VADEnabled, "Yes", "No"))
		put("spa_ringer_volume", volume)
		if len(codecs) > 0 {
			name := map[string]string{"pcmu": "G711u", "pcma": "G711a", "g722": "G722", "g729": "G729a", "opus": "OPUS"}
			for i := 0; i < 3; i++ {
				v := "Unspecified"
				if i < len(codecs) {
					v = name[codecs[i]]
				}
				set[fmt.Sprintf("spa_codec_%d", i+1)] = v
			}
			for _, c := range []string{"g722", "g729", "opus"} {
				set["spa_"+c+"_enable"] = onOff(position(codecs, c) > 0, "Yes", "No")
			}
		}
	case "snom":
		put("snom_language", language(map[string]string{"en": "English", "es": "Español", "fr": "Français", "de": "Deutsch"}))
		put("snom_date_us_format", date("on", "off", "on"))
		put("snom_time_24_format", clock("on", "off"))
		put("snom_profile_call_waiting", onOff(p.CallWaitingEnabled, "on", "off"))
		put("snom_ringer_volume", volume)
		if p.EncryptionEnabled {
			set["snom_srtp"] = "on"
		}
		if len(codecs) > 0 {
			set["snom_codec"] = strings.Join(codecs, ",") + ",telephone-event"
		}
	case "fanvil":
		put("fanvil_time_display", clock("0", "1"))
		put("fanvil_call_waiting", onOff(p.CallWaitingEnabled, "1", "0"))
		put("fanvil_vad", onOff(p.VADEnabled, "1", "0"))
		if len(codecs) > 0 {
			set["fanvil_codecs"] = strings.ToUpper(strings.Join(codecs, ","))
		}
	}
}

// profileCodecs reads a profile's codecs, in order, leaving out those the
// template shows its phones don't have. A phone left with none keeps its own.
func profileCodecs(list, maker, text string) []string {
	var out []string
	for _, c := range strings.Split(list, ",") {
		c = strings.ToLower(strings.TrimSpace(c))
		switch c {
		case "pcmu", "pcma", "g729":
		case "g722":
			if maker == "grandstream" && !strings.Contains(text, "G.722") {
				continue
			}
		case "opus":
			if maker == "snom" || (maker != "yealink" && maker != "poly" && !strings.Contains(text, "OPUS")) {
				continue
			}
		default:
			continue
		}
		if position(out, c) == 0 {
			out = append(out, c)
		}
	}
	return out
}

// position is where s stands in list, from 1; 0 when it isn't there.
func position(list []string, s string) int {
	for i, v := range list {
		if v == s {
			return i + 1
		}
	}
	return 0
}

// MigrateDeviceProfileAudio clears the old column defaults, a volume of 7
// and silence detection on. For most of their life no form saved these two,
// so profiles hold them without anyone having chosen them, and phones are
// about to be given them.
func MigrateDeviceProfileAudio(db *gorm.DB) error {
	return RunOnce(db, "device_profile_audio_v1", func(tx *gorm.DB) error {
		if err := tx.Unscoped().Model(&DeviceProfile{}).Where("default_volume = 7").UpdateColumn("DefaultVolume", 0).Error; err != nil {
			return err
		}
		return tx.Unscoped().Model(&DeviceProfile{}).Where("vad_enabled = ?", true).UpdateColumn("VADEnabled", false).Error
	})
}

// clockChange is when a place changes its clocks: the nth weekday of a
// month (5 is the last), at an hour of the clock before the change.
type clockChange struct {
	month   time.Month
	week    int
	weekday time.Weekday
	hour    int
}

// clockRule is a place's time: its offset from UTC in seconds, and its
// summer time if it has one.
type clockRule struct {
	offset     int
	summer     bool
	start, end clockChange
}

// readClockRule works a place's rule out from its coming clock changes. A
// place whose clocks don't move one hour forward and back each year, twice,
// counts as having no summer time and keeps today's offset; phones get the
// next one when they fetch their settings again.
func readClockRule(loc *time.Location, now time.Time) clockRule {
	_, today := now.In(loc).Zone()
	fixed := clockRule{offset: today}
	type change struct {
		at     time.Time // on the clock before the change
		before int
		after  int
	}
	var changes []change
	for t := now.In(loc); len(changes) < 12; {
		_, end := t.ZoneBounds()
		if end.IsZero() {
			break
		}
		_, before := end.Add(-time.Second).Zone()
		_, after := end.Zone()
		if before != after {
			changes = append(changes, change{end.In(time.FixedZone("", before)), before, after})
		}
		t = end
	}
	if len(changes) < 2 || changes[1].at.Sub(now) > 370*24*time.Hour {
		return fixed
	}
	first, second := changes[0], changes[1]
	if first.before != second.after || abs(first.after-first.before) != 3600 {
		return fixed
	}
	// Later years tell "the last Sunday" from "the fourth".
	rule := func(from int) clockChange {
		c := changes[from]
		out := clockChange{c.at.Month(), (c.at.Day()-1)/7 + 1, c.at.Weekday(), c.at.Hour()}
		last := true
		for i := from; i < len(changes); i += 2 {
			at := changes[i].at
			last = last && at.AddDate(0, 0, 7).Month() != at.Month()
		}
		if last {
			out.week = 5
		} else if out.week == 5 {
			out.week = 4
		}
		return out
	}
	r := clockRule{offset: min(first.before, first.after), summer: true, start: rule(0), end: rule(1)}
	if first.after < first.before {
		r.start, r.end = r.end, r.start
	}
	return r
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

// hoursMinutes writes an offset as sign, hours and minutes in the given form.
func hoursMinutes(offset int, form string) string {
	sign := "+"
	if offset < 0 {
		sign = "-"
	}
	return fmt.Sprintf(form, sign, abs(offset)/3600, abs(offset)%3600/60)
}

func addTimeZone(set map[string]string, maker, zone string, r clockRule) {
	flag := func(yes, no string) string {
		if r.summer {
			return yes
		}
		return no
	}
	monday1 := func(d time.Weekday) int { return (int(d)+6)%7 + 1 } // Monday 1 ... Sunday 7
	switch maker {
	case "yealink":
		set["yealink_time_zone"] = "0"
		if r.offset != 0 {
			set["yealink_time_zone"] = strings.TrimSuffix(hoursMinutes(r.offset, "%s%d:%02d"), ":00")
		}
		set["yealink_summer_time"] = flag("1", "0")
		if r.summer {
			set["yealink_dst_type"] = "1" // by week
			for name, c := range map[string]clockChange{"start": r.start, "end": r.end} {
				set["yealink_time_zone_"+name+"_time"] = fmt.Sprintf("%d/%d/%d/%d", c.month, c.week, monday1(c.weekday), c.hour)
			}
		}
	case "poly":
		set["polycom_gmt_offset"] = fmt.Sprint(r.offset)
		set["daylight_savings_enabled"] = flag("true", "false")
		if r.summer {
			for name, c := range map[string]clockChange{"start": r.start, "stop": r.end} {
				last := "0"
				if c.week == 5 {
					last = "1"
				}
				set["daylight_savings_"+name+"_month"] = fmt.Sprint(int(c.month))
				set["daylight_savings_"+name+"_day"] = fmt.Sprint((c.week-1)%4*7 + 1) // 1, 8, 15, 22; unused for the last
				set["daylight_savings_"+name+"_time"] = fmt.Sprint(c.hour)
				set["polycom_dst_"+name+"_weekday"] = fmt.Sprint(int(c.weekday) + 1)
				set["polycom_dst_"+name+"_last"] = last
			}
		}
	case "grandstream":
		// A POSIX rule, whose offsets count the other way.
		tz := "STD" + strings.TrimSuffix(hoursMinutes(-r.offset, "%s%d:%02d"), ":00")
		if r.summer {
			tz += "DST" + strings.TrimSuffix(hoursMinutes(-r.offset-3600, "%s%d:%02d"), ":00")
			for _, c := range []clockChange{r.start, r.end} {
				tz += fmt.Sprintf(",M%d.%d.%d/%02d:00:00", c.month, c.week, c.weekday, c.hour)
			}
		}
		set["grandstream_gxp_time_zone"] = "customize"
		set["grandstream_custom_time_zone"] = tz
	case "cisco":
		set["spa_time_zone"] = ciscoZone(r.offset)
		set["spa_daylight_saving"] = flag("Yes", "No")
		if r.summer {
			for name, c := range map[string]clockChange{"start": r.start, "stop": r.end} {
				day := (c.week-1)*7 + 1 // the first such weekday from this day on
				if c.week == 5 {
					day = -1
				}
				set["daylight_savings_"+name+"_month"] = fmt.Sprint(int(c.month))
				set["daylight_savings_"+name+"_day"] = fmt.Sprint(day)
				set["daylight_savings_"+name+"_weekday"] = fmt.Sprint(monday1(c.weekday))
				set["daylight_savings_"+name+"_time"] = fmt.Sprint(c.hour)
			}
		}
	case "snom":
		if code := snomZones[zone]; code != "" {
			set["snom_time_zone"] = code
		}
	case "fanvil":
		set["fanvil_time_zone"] = fmt.Sprint(r.offset / 900) // quarter hours
		set["fanvil_time_zone_name"] = "UTC" + strings.TrimSuffix(hoursMinutes(r.offset, "%s%d:%02d"), ":00")
		set["fanvil_enable_dst"] = flag("2", "0") // by the rule below
		if r.summer {
			set["fanvil_dst_fixed_type"] = "2" // by week
			for name, c := range map[string]clockChange{"start": r.start, "end": r.end} {
				set["fanvil_dst_"+name+"_mon"] = fmt.Sprint(int(c.month))
				set["fanvil_dst_"+name+"_week"] = fmt.Sprint(c.week)
				set["fanvil_dst_"+name+"_wday"] = fmt.Sprint(int(c.weekday))
				set["fanvil_dst_"+name+"_hour"] = fmt.Sprint(c.hour)
			}
		}
	}
}

// ciscoZone names an offset as these phones list it. The few they don't list
// get the closest one.
func ciscoZone(offset int) string {
	best := 0
	for _, m := range []int{-720, -660, -600, -540, -480, -420, -360, -300, -240, -210, -180, -120, -60, 0, 60, 120, 180, 210, 240, 270,
		300, 330, 345, 360, 390, 420, 480, 540, 570, 600, 660, 720, 780, 840} {
		if abs(m*60-offset) < abs(best-offset) {
			best = m * 60
		}
	}
	if best == 0 {
		return "GMT"
	}
	return "GMT" + hoursMinutes(best, "%s%02d:%02d")
}

// SnomZones are the time zones Snom phones have a code for. The phone holds
// the summer time rules, so a place without a code of its own is left out
// rather than given a neighbour's.
func SnomZones() []string {
	out := make([]string, 0, len(snomZones))
	for z := range snomZones {
		out = append(out, z)
	}
	return out
}

var snomZones = map[string]string{
	"Pacific/Honolulu": "USA-10", "America/Anchorage": "USA-9", "America/Los_Angeles": "USA-8", "America/Denver": "USA-7",
	"America/Phoenix": "USA2-7", "America/Chicago": "USA-6", "America/New_York": "USA-5", "America/Detroit": "USA-5",
	"America/Vancouver": "CAN-8", "America/Edmonton": "CAN-7", "America/Winnipeg": "CAN-6", "America/Regina": "CAN2-6",
	"America/Toronto": "CAN-5", "America/Montreal": "CAN-5", "America/Halifax": "CAN-4", "America/St_Johns": "CAN-3.5",
	"America/Nassau": "BHS-5", "America/Havana": "CUB-5", "Atlantic/Bermuda": "BMU-4", "America/Port_of_Spain": "TTB-4",
	"Atlantic/Faroe": "FRO-0", "Atlantic/Faeroe": "FRO-0", "Europe/Dublin": "IRL-0", "Europe/Lisbon": "PRT-0", "Atlantic/Azores": "PRT-1",
	"Atlantic/Canary": "ESP-0", "Europe/London": "GBR-0", "Europe/Tirane": "ALB+1", "Europe/Vienna": "AUT+1", "Europe/Brussels": "BEL+1",
	"Europe/Zagreb": "HRV+1", "Europe/Prague": "CZE+1", "Europe/Copenhagen": "DNK+1", "Europe/Paris": "FRA+1", "Europe/Berlin": "GER+1",
	"Europe/Budapest": "HUN+1", "Europe/Rome": "ITA+1", "Europe/Luxembourg": "LUX+1", "Europe/Skopje": "MAK+1", "Europe/Amsterdam": "NLD+1",
	"Europe/Oslo": "NOR+1", "Europe/Warsaw": "POL+1", "Europe/Bratislava": "SVK+1", "Europe/Madrid": "ESP+1", "Europe/Stockholm": "SWE+1",
	"Europe/Zurich": "CHE+1", "Europe/Gibraltar": "GIB+1", "Europe/Belgrade": "YUG+1", "Europe/Sofia": "BGR+2", "Asia/Nicosia": "CYP+2",
	"Europe/Tallinn": "EST+2", "Europe/Helsinki": "FIN+2", "Europe/Athens": "GRC+2", "Asia/Jerusalem": "ISR+2", "Europe/Riga": "LVA+2",
	"Europe/Chisinau": "MDA+2", "Europe/Bucharest": "ROU+2", "Europe/Kyiv": "UKR+2", "Europe/Kiev": "UKR+2",
	"Africa/Nairobi": "EAT+3", "Asia/Kolkata": "IND+5.5", "Asia/Calcutta": "IND+5.5", "Asia/Bangkok": "THA+7", "Asia/Singapore": "SGP+8",
	"Asia/Seoul": "KOR+8", "Asia/Tokyo": "JPN+9", "Pacific/Auckland": "NZL+12",
}
