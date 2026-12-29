package models

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"strings"
)

var (
	tenantStream = regexp.MustCompile(`^tenant_(\d+)(?:_|$)`)
	streamName   = regexp.MustCompile(`^[\w-]+$`)
	ringVar      = regexp.MustCompile(`\$\{[a-z]{2,4}-ring\}`)
	recordingRef = regexp.MustCompile(`^[\w.+*#/-]+\.(?:wav|mp3)$`)
	recordLimit  = regexp.MustCompile(`^\+?\d+$`)
)

// ownSoundFile reports whether a clean absolute path is a stock sound or
// one of the tenant's own, so never another tenant's.
func ownSoundFile(tenantID uint, clean string) error {
	if !strings.HasPrefix(clean, SoundsRoot+"/") {
		return fmt.Errorf("%q is outside the sound directory", clean)
	}
	for _, dir := range []string{SoundsRoot + "/tenants", MusicRoot + "/tenants"} {
		if (clean == dir || strings.HasPrefix(clean, dir+"/")) && !strings.HasPrefix(clean, fmt.Sprintf("%s/%d/", dir, tenantID)) {
			return fmt.Errorf("%q belongs to another tenant", clean)
		}
	}
	return nil
}

// CheckTenantSound checks what a tenant wants played, as FreeSWITCH takes
// it: a stock sound (ivr/ivr-welcome.wav), a file of the tenant's own
// sounds, music or recordings, a tone, or a music stream that isn't another
// tenant's. domain is where its recordings are; "" allows none.
func CheckTenantSound(tenantID uint, domain, ref string) error {
	ref = ringVar.ReplaceAllString(strings.TrimSpace(ref), "%(1,1,1)")
	// "a!b" plays a, then b.
	for _, f := range strings.Split(strings.TrimPrefix(ref, "file_string://"), "!") {
		if err := checkTenantSound(tenantID, domain, strings.TrimSpace(f)); err != nil {
			return err
		}
	}
	return nil
}

func checkTenantSound(tenantID uint, domain, ref string) error {
	if name, ok := strings.CutPrefix(ref, "local_stream://"); ok {
		m := tenantStream.FindStringSubmatch(name)
		if !streamName.MatchString(name) || m != nil && m[1] != fmt.Sprint(tenantID) {
			return fmt.Errorf("%q isn't one of your music streams", ref)
		}
		return nil
	}
	tone, isTone := strings.CutPrefix(ref, "tone_stream://")
	if !isTone {
		tone, isTone = strings.CutPrefix(ref, "silence_stream://")
	}
	if isTone || strings.HasPrefix(ref, "%(") {
		return CheckTone(tone)
	}
	return checkTenantSoundFile(tenantID, domain, ref)
}

// CheckTone checks a tone written out: it may not read one from a file.
func CheckTone(tone string) error {
	if strings.ContainsAny(tone, "\r\n${}/") || strings.Contains(strings.ToLower(tone), "path=") {
		return fmt.Errorf("%q is not a valid tone", tone)
	}
	return nil
}

func checkTenantSoundFile(tenantID uint, domain, f string) error {
	f = strings.TrimPrefix(f, "${sound_prefix}/")
	if rest, ok := strings.CutPrefix(f, "${sounds_dir}/"); ok {
		f = SoundsRoot + "/" + rest
	}
	if rest, ok := strings.CutPrefix(f, "${recordings_dir}/"); ok {
		f = CallRecordingsRoot + "/" + rest
	}
	if !strings.HasPrefix(f, "/") {
		return checkRelSoundPath(f)
	}
	if path.Clean(f) != f || !safeSoundPath(f) {
		return fmt.Errorf("%q is not a valid sound path", f)
	}
	if domain != "" && strings.HasPrefix(f, CallRecordingsRoot+"/"+domain+"/") {
		return nil
	}
	return ownSoundFile(tenantID, f)
}

// CheckTenantRecording checks where a tenant's dialplan records to:
// a .wav or .mp3 in its own recordings folder, and how long for.
func CheckTenantRecording(domain, arg string) error {
	f := strings.Fields(strings.ReplaceAll(arg, "${uuid}", "uuid"))
	if len(f) == 0 || len(f) > 2 || len(f) == 2 && !recordLimit.MatchString(f[1]) {
		return errors.New("enter one file, and seconds if there is a limit")
	}
	file := f[0]
	if rest, ok := strings.CutPrefix(file, "${recordings_dir}/"); ok {
		file = CallRecordingsRoot + "/" + rest
	}
	if domain == "" || !strings.HasPrefix(file, CallRecordingsRoot+"/"+domain+"/") || path.Clean(file) != file || !recordingRef.MatchString(file) {
		return errors.New("record to a .wav or .mp3 in ${recordings_dir}/${domain_name}/, like ${recordings_dir}/${domain_name}/${uuid}.wav")
	}
	return nil
}
