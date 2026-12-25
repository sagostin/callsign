package models

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// MusicRoot is where hold music lives, laid out <rate>/[<folder>/]<file>
// for the system and tenants/<id>/<rate>/[<folder>/]<file> for a tenant.
// FreeSWITCH reads the same folder as $${sounds_dir}/music. A var so tests
// can point it elsewhere.
var MusicRoot = MediaStorageRoot + "/music"

// MusicStream is one local_stream: a folder of music per sample rate.
// FreeSWITCH plays local_stream://<Name> from <Name>/<rate> when the call's
// rate has a folder, else from <Name>, so Dirs holds every rate found and
// the lowest rate also serves as <Name> itself.
type MusicStream struct {
	Name  string         `json:"name"`  // local_stream name, e.g. tenant_3_jazz
	Label string         `json:"label"` // what pickers show
	Value string         `json:"value"` // local_stream://<Name>
	Dirs  map[int]string `json:"-"`     // rate → folder (absolute, under MusicRoot)
}

var (
	musicRateRe   = regexp.MustCompile(`^[0-9]{4,6}$`)
	musicFolderRe = regexp.MustCompile(`[^a-z0-9_-]+`)
)

// isMusicFile reports whether name is a format local_stream plays.
func isMusicFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".wav", ".mp3", ".ogg":
		return !strings.HasPrefix(name, ".")
	}
	return false
}

// hasMusic reports whether dir holds at least one playable file directly.
func hasMusic(dir string) bool {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false
	}
	for _, e := range entries {
		if !e.IsDir() && isMusicFile(e.Name()) {
			return true
		}
	}
	return false
}

// scanMusic finds the streams under base (a folder of rate folders): the
// files directly in each rate folder are stream name, and each subfolder
// is stream name_<folder>. Only folders with music in them count.
func scanMusic(base, name, label string) []MusicStream {
	rates, err := os.ReadDir(base)
	if err != nil {
		return nil
	}
	byName := map[string]*MusicStream{}
	add := func(n, l string, rate int, dir string) {
		s := byName[n]
		if s == nil {
			s = &MusicStream{Name: n, Label: l, Value: "local_stream://" + n, Dirs: map[int]string{}}
			byName[n] = s
		}
		s.Dirs[rate] = dir
	}
	for _, r := range rates {
		if !r.IsDir() || !musicRateRe.MatchString(r.Name()) {
			continue
		}
		rate, _ := strconv.Atoi(r.Name())
		rateDir := filepath.Join(base, r.Name())
		if hasMusic(rateDir) {
			add(name, label, rate, rateDir)
		}
		subs, _ := os.ReadDir(rateDir)
		for _, f := range subs {
			if !f.IsDir() {
				continue
			}
			slug := strings.Trim(musicFolderRe.ReplaceAllString(strings.ToLower(f.Name()), "_"), "_")
			if slug == "" || !hasMusic(filepath.Join(rateDir, f.Name())) {
				continue
			}
			add(name+"_"+slug, label+": "+f.Name(), rate, filepath.Join(rateDir, f.Name()))
		}
	}
	out := make([]MusicStream, 0, len(byName))
	for _, s := range byName {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i].Name) != len(out[j].Name) {
			return len(out[i].Name) < len(out[j].Name) // the plain stream first
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// SystemMusicStreams are the server's own hold music: "default" is the
// files directly in the rate folders (the stock music), and each folder in
// them is a stream too. "default" is always listed, so it can be picked
// even before any music is installed.
func SystemMusicStreams() []MusicStream {
	streams := scanMusic(MusicRoot, "default", "Server music")
	if len(streams) == 0 || streams[0].Name != "default" {
		streams = append([]MusicStream{{Name: "default", Label: "Server music", Value: "local_stream://default", Dirs: map[int]string{}}}, streams...)
	}
	return streams
}

// TenantMusicName is the local_stream name of a tenant's own music.
func TenantMusicName(tenantID uint) string { return fmt.Sprintf("tenant_%d", tenantID) }

// TenantMusicStreams are a tenant's uploaded hold music: the files directly
// in its rate folders are local_stream://tenant_<id>, and each folder is
// tenant_<id>_<folder>.
func TenantMusicStreams(tenantID uint) []MusicStream {
	base := filepath.Join(MusicRoot, "tenants", strconv.FormatUint(uint64(tenantID), 10))
	return scanMusic(base, TenantMusicName(tenantID), "Your music")
}

// TenantHoldMusic is what a tenant's calls hold to when nothing more
// specific is set: its own music when it has uploaded some (in any folder),
// else "" (the server default).
func TenantHoldMusic(tenantID uint) string {
	streams := TenantMusicStreams(tenantID)
	for _, s := range streams {
		if s.Name == TenantMusicName(tenantID) {
			return s.Value
		}
	}
	if len(streams) > 0 {
		return streams[0].Value
	}
	return ""
}

// StreamRates are the rates of s in ascending order.
func (s MusicStream) StreamRates() []int {
	rates := make([]int, 0, len(s.Dirs))
	for r := range s.Dirs {
		rates = append(rates, r)
	}
	sort.Ints(rates)
	return rates
}
