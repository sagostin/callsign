package models

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"callsign/services/audio"
)

// Hold music as people see it: playlists of tracks. On disk a playlist is a
// folder in each rate's folder (MusicRoot), and a track one file per rate.
// The rates stay out of sight.

// MainPlaylist is the key of the files directly in the rate folders: the
// server's stock music, or a tenant's music from before it had playlists.
const MainPlaylist = "_main"

// playlistNamesFile holds playlists' names by key, in the same folder as
// the rates. A playlist is in it before it has a track.
const playlistNamesFile = "playlists.json"

var playlistMu sync.Mutex

// Track is one piece of music.
type Track struct {
	Name    string         `json:"name"`
	Seconds float64        `json:"seconds"` // 0 when unknown
	Files   map[int]string `json:"-"`       // rate → file
}

// Playlist is a MusicStream with its tracks.
type Playlist struct {
	Key    string  `json:"key"`
	Name   string  `json:"name"`
	Value  string  `json:"value"` // local_stream://…, what settings hold
	Tracks []Track `json:"tracks"`
}

// musicBase is where a tenant's music is, or with 0 the server's.
func musicBase(tenantID uint) (base, stream, label string) {
	if tenantID == 0 {
		return MusicRoot, "default", "Server music"
	}
	return filepath.Join(MusicRoot, "tenants", strconv.FormatUint(uint64(tenantID), 10)), TenantMusicName(tenantID), "Your music"
}

func musicSlug(folder string) string {
	return strings.Trim(musicFolderRe.ReplaceAllString(strings.ToLower(folder), "_"), "_")
}

func playlistNames(base string) map[string]string {
	names := map[string]string{}
	if b, err := os.ReadFile(filepath.Join(base, playlistNamesFile)); err == nil {
		json.Unmarshal(b, &names)
	}
	return names
}

func editPlaylistNames(base string, edit func(map[string]string)) error {
	playlistMu.Lock()
	defer playlistMu.Unlock()
	names := playlistNames(base)
	edit(names)
	if err := os.MkdirAll(base, 0o755); err != nil {
		return err
	}
	b, _ := json.MarshalIndent(names, "", "  ")
	tmp := filepath.Join(base, "."+playlistNamesFile)
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(base, playlistNamesFile))
}

// musicRates are the rate folders of a base.
func musicRates(base string) []int {
	var rates []int
	entries, _ := os.ReadDir(base)
	for _, e := range entries {
		if e.IsDir() && musicRateRe.MatchString(e.Name()) {
			r, _ := strconv.Atoi(e.Name())
			rates = append(rates, r)
		}
	}
	return rates
}

// playlistFolder is a playlist's folder at a rate, whether or not it's
// there yet.
func playlistFolder(base, key string, rate int) string {
	dir := filepath.Join(base, strconv.Itoa(rate))
	if key == MainPlaylist {
		return dir
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && musicSlug(e.Name()) == key {
			return filepath.Join(dir, e.Name())
		}
	}
	return filepath.Join(dir, key)
}

func trackName(file string) string { return strings.TrimSuffix(file, filepath.Ext(file)) }

// Playlists are a tenant's own, or with 0 the server's. The server's main
// one is always there.
func Playlists(tenantID uint) []Playlist {
	base, stream, label := musicBase(tenantID)
	names := playlistNames(base)
	keys := map[string]string{} // key → name
	for k, n := range names {
		keys[k] = n
	}
	rates := musicRates(base)
	for _, r := range rates {
		dir := filepath.Join(base, strconv.Itoa(r))
		if (tenantID == 0 || hasMusic(dir)) && keys[MainPlaylist] == "" {
			keys[MainPlaylist] = label
		}
		entries, _ := os.ReadDir(dir)
		for _, e := range entries {
			if k := musicSlug(e.Name()); e.IsDir() && k != "" && keys[k] == "" && hasMusic(filepath.Join(dir, e.Name())) {
				keys[k] = e.Name()
			}
		}
	}
	if tenantID == 0 && keys[MainPlaylist] == "" {
		keys[MainPlaylist] = label
	}
	out := make([]Playlist, 0, len(keys))
	for k, n := range keys {
		p := Playlist{Key: k, Name: n, Value: "local_stream://" + stream, Tracks: []Track{}}
		if k != MainPlaylist {
			p.Value += "_" + k
		}
		tracks := map[string]*Track{}
		for _, r := range rates {
			dir := playlistFolder(base, k, r)
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if e.IsDir() || !isMusicFile(e.Name()) {
					continue
				}
				name := trackName(e.Name())
				if tracks[name] == nil {
					tracks[name] = &Track{Name: name, Files: map[int]string{}}
				}
				tracks[name].Files[r] = filepath.Join(dir, e.Name())
			}
		}
		for _, t := range tracks {
			for _, f := range t.Files {
				if t.Seconds = audio.Seconds(f); t.Seconds > 0 {
					break
				}
			}
			p.Tracks = append(p.Tracks, *t)
		}
		sort.Slice(p.Tracks, func(i, j int) bool { return p.Tracks[i].Name < p.Tracks[j].Name })
		out = append(out, p)
	}
	sort.Slice(out, func(i, j int) bool {
		if (out[i].Key == MainPlaylist) != (out[j].Key == MainPlaylist) {
			return out[i].Key == MainPlaylist
		}
		return strings.ToLower(out[i].Name) < strings.ToLower(out[j].Name)
	})
	return out
}

// FindPlaylist is one of Playlists by its key.
func FindPlaylist(tenantID uint, key string) *Playlist {
	for _, p := range Playlists(tenantID) {
		if p.Key == key {
			return &p
		}
	}
	return nil
}

// Track is a playlist's track by name.
func (p *Playlist) Track(name string) *Track {
	for i := range p.Tracks {
		if p.Tracks[i].Name == name {
			return &p.Tracks[i]
		}
	}
	return nil
}

// CleanAudioName is a name safe as part of a file name: letters in any
// script, digits, spaces and a little punctuation.
func CleanAudioName(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) || strings.ContainsRune(" -_()'&", r) {
			return r
		}
		return ' '
	}, s)
	r := []rune(strings.Join(strings.Fields(s), " "))
	if len(r) > 60 {
		r = r[:60]
	}
	return strings.TrimSpace(string(r))
}

// NewPlaylist adds an empty playlist.
func NewPlaylist(tenantID uint, name string) (*Playlist, error) {
	if name = CleanAudioName(name); name == "" {
		return nil, fmt.Errorf("Give the playlist a name")
	}
	all := Playlists(tenantID)
	key := musicSlug(name)
	taken := map[string]bool{"": true}
	for _, p := range all {
		if strings.EqualFold(p.Name, name) {
			return nil, fmt.Errorf("There's already a playlist called %s", p.Name)
		}
		taken[p.Key] = true
	}
	for i, k := 2, key; taken[key]; i++ {
		if k == "" {
			k = "playlist"
		}
		key = fmt.Sprintf("%s_%d", k, i)
	}
	base, _, _ := musicBase(tenantID)
	if err := editPlaylistNames(base, func(n map[string]string) { n[key] = name }); err != nil {
		return nil, err
	}
	return FindPlaylist(tenantID, key), nil
}

// RenamePlaylist changes only what a playlist is called: whatever plays it
// goes on doing so.
func RenamePlaylist(tenantID uint, key, name string) error {
	if name = CleanAudioName(name); name == "" {
		return fmt.Errorf("Give the playlist a name")
	}
	for _, p := range Playlists(tenantID) {
		if p.Key != key && strings.EqualFold(p.Name, name) {
			return fmt.Errorf("There's already a playlist called %s", p.Name)
		}
	}
	base, _, _ := musicBase(tenantID)
	return editPlaylistNames(base, func(n map[string]string) { n[key] = name })
}

// DeletePlaylist removes a playlist and its tracks.
func DeletePlaylist(tenantID uint, key string) error {
	p := FindPlaylist(tenantID, key)
	if p == nil {
		return os.ErrNotExist
	}
	for _, t := range p.Tracks {
		if err := t.Remove(); err != nil {
			return err
		}
	}
	base, _, _ := musicBase(tenantID)
	if key != MainPlaylist {
		for _, r := range musicRates(base) {
			os.Remove(playlistFolder(base, key, r)) // only if empty
		}
	}
	return editPlaylistNames(base, func(n map[string]string) { delete(n, key) })
}

// KeepPlaylist writes down a playlist's name, so it's still there without a
// track. The main one of a tenant goes with its last track.
func KeepPlaylist(tenantID uint, p *Playlist) error {
	if p.Key == MainPlaylist {
		return nil
	}
	base, _, _ := musicBase(tenantID)
	return editPlaylistNames(base, func(n map[string]string) { n[p.Key] = p.Name })
}

// OwnMusicStreams are the streams of a tenant's own music, or with 0 of the
// server's.
func OwnMusicStreams(tenantID uint) []MusicStream {
	if tenantID == 0 {
		return SystemMusicStreams()
	}
	return TenantMusicStreams(tenantID)
}

// Remove deletes a track at every rate.
func (t *Track) Remove() error {
	for _, f := range t.Files {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// TrackFiles are the files to write for a new track, under a name the
// playlist doesn't have.
func (p *Playlist) TrackFiles(tenantID uint, name string) (string, []audio.Out) {
	if name = CleanAudioName(name); name == "" {
		name = "Track"
	}
	for i, n := 2, name; p.Track(name) != nil; i++ {
		name = fmt.Sprintf("%s %d", n, i)
	}
	base, _, _ := musicBase(tenantID)
	var outs []audio.Out
	for _, r := range audio.CallRates {
		outs = append(outs, audio.Out{Path: filepath.Join(playlistFolder(base, p.Key, r), name+".wav"), Rate: r})
	}
	return name, outs
}

// Missing are the files a track lacks, and the best one to make them from.
func (p *Playlist) Missing(tenantID uint, t Track) (from string, outs []audio.Out) {
	base, _, _ := musicBase(tenantID)
	best := 0
	for r, f := range t.Files {
		if r > best {
			best, from = r, f
		}
	}
	for _, r := range audio.CallRates {
		if t.Files[r] == "" {
			outs = append(outs, audio.Out{Path: filepath.Join(playlistFolder(base, p.Key, r), t.Name+".wav"), Rate: r})
		}
	}
	return from, outs
}
