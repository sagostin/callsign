package models

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"callsign/services/audio"
)

// The built-in prompts ("Please enter your PIN"), and replacing them: the
// system admin for everyone, by putting another file in the sound pack, and
// a tenant for itself, with a file of its own (PromptFile finds it).

// replacedDir keeps what the system admin replaced: the new files under
// new, laid out as the packs are, and the pack's own under original.
const replacedDir = "replaced"

// ReplacedPromptsRoot is where the replacements are kept, for backups.
func ReplacedPromptsRoot() string { return filepath.Join(PromptsRoot, replacedDir, "new") }

func originalPrompts() string { return filepath.Join(PromptsRoot, replacedDir, "original") }

// Prompt is one built-in prompt.
type Prompt struct {
	Path  string `json:"path"` // ivr/ivr-welcome.wav
	Group string `json:"group"`
	Name  string `json:"name"`
	// Replaced says who put another recording in its place: "tenant" or
	// "system", else "".
	Replaced string `json:"replaced"`
}

var (
	promptGroups = map[string]string{
		"ivr": "Menus and calls", "voicemail": "Voicemail", "conference": "Conferences", "digits": "Numbers",
		"time": "Dates and times", "currency": "Money", "directory": "Dial by name", "misc": "Other",
		"ascii": "Letters and symbols", "phonetic-ascii": "Letters, spelled out",
	}
	promptPath = regexp.MustCompile(`^[a-z-]+/[A-Za-z0-9_#*+.-]+\.wav$`)
	promptHead = regexp.MustCompile(`^(ivr|vm|conf|dir|voicemail|currency)-`)
	// ErrNoPrompt is a prompt or pack that isn't installed.
	ErrNoPrompt = errors.New("That prompt isn't installed")
)

func promptName(file string) string {
	n := promptHead.ReplaceAllString(strings.TrimSuffix(file, ".wav"), "")
	n = strings.Join(strings.Fields(strings.NewReplacer("_", " ", "-", " ").Replace(n)), " ")
	if n == "" {
		return file
	}
	return strings.ToUpper(n[:1]) + n[1:]
}

func serverPack(pack string) bool {
	return packPath.MatchString(pack) && isDir(filepath.Join(PromptsRoot, pack))
}

// promptFiles are a prompt's files under a root, by rate (0: no rate).
func promptFiles(root, pack, prompt string) map[int]string {
	out := map[int]string{}
	dir, file := filepath.Split(prompt)
	if p := filepath.Join(root, pack, prompt); isFile(p) {
		out[0] = p
	}
	for _, r := range []int{8000, 16000, 32000, 48000} {
		if p := filepath.Join(root, pack, dir, strconv.Itoa(r), file); isFile(p) {
			out[r] = p
		}
	}
	return out
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

// Prompts lists a pack's prompts as a tenant has them, or with 0 the
// server.
func Prompts(tenantID uint, pack string) ([]Prompt, error) {
	if !serverPack(pack) {
		return nil, ErrNoPrompt
	}
	root := filepath.Join(PromptsRoot, pack)
	seen := map[string]bool{}
	var out []Prompt
	filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(root, p)
		parts := strings.Split(filepath.ToSlash(rel), "/")
		if len(parts) == 3 && musicRateRe.MatchString(parts[1]) {
			parts = []string{parts[0], parts[2]}
		}
		path := strings.Join(parts, "/")
		if len(parts) != 2 || promptGroups[parts[0]] == "" || !promptPath.MatchString(path) || seen[path] {
			return nil
		}
		seen[path] = true
		pr := Prompt{Path: path, Group: promptGroups[parts[0]], Name: promptName(parts[1])}
		if tenantID != 0 && hasPrompt(filepath.Join(tenantSounds(tenantID), pack), path) {
			pr.Replaced = "tenant"
		} else if hasPrompt(filepath.Join(ReplacedPromptsRoot(), pack), path) {
			pr.Replaced = "system"
		}
		out = append(out, pr)
		return nil
	})
	sort.Slice(out, func(i, j int) bool {
		if out[i].Group != out[j].Group {
			return out[i].Group < out[j].Group
		}
		return out[i].Name < out[j].Name
	})
	return out, nil
}

// PromptAudio is the file a tenant's calls (0: everyone's) hear for a
// prompt, the best rate there is.
func PromptAudio(tenantID uint, pack, prompt string) (string, error) {
	if !serverPack(pack) || !promptPath.MatchString(prompt) {
		return "", ErrNoPrompt
	}
	roots := []string{PromptsRoot}
	if tenantID != 0 {
		roots = []string{tenantSounds(tenantID), PromptsRoot}
	}
	for _, root := range roots {
		files := promptFiles(root, pack, prompt)
		for _, r := range []int{48000, 32000, 16000, 8000, 0} {
			if files[r] != "" {
				return files[r], nil
			}
		}
	}
	return "", ErrNoPrompt
}

// ReplacePrompt has a prompt play new audio instead: for a tenant, or with
// 0 for everyone. make writes the audio to the files it's given.
func ReplacePrompt(tenantID uint, pack, prompt string, make func([]audio.Out) error) error {
	if !serverPack(pack) || !promptPath.MatchString(prompt) {
		return ErrNoPrompt
	}
	stock := promptFiles(PromptsRoot, pack, prompt)
	if len(stock) == 0 {
		return ErrNoPrompt
	}
	root := ReplacedPromptsRoot()
	if tenantID != 0 {
		root = tenantSounds(tenantID)
	}
	var outs []audio.Out
	for r, f := range stock {
		rel, _ := filepath.Rel(PromptsRoot, f)
		if r == 0 {
			r = audio.VoiceRate
		}
		outs = append(outs, audio.Out{Path: filepath.Join(root, rel), Rate: r})
	}
	if err := make(outs); err != nil || tenantID != 0 {
		return err
	}
	return ApplyReplacedPrompts()
}

// RestorePrompt goes back to the audio before: for a tenant the server's,
// for the server the sound pack's own.
func RestorePrompt(tenantID uint, pack, prompt string) error {
	if !serverPack(pack) || !promptPath.MatchString(prompt) {
		return ErrNoPrompt
	}
	if tenantID != 0 {
		return removeAll(promptFiles(tenantSounds(tenantID), pack, prompt))
	}
	for _, f := range promptFiles(originalPrompts(), pack, prompt) {
		rel, _ := filepath.Rel(originalPrompts(), f)
		if err := os.Rename(f, filepath.Join(PromptsRoot, rel)); err != nil {
			return err
		}
	}
	return removeAll(promptFiles(ReplacedPromptsRoot(), pack, prompt))
}

func removeAll(files map[int]string) error {
	for _, f := range files {
		if err := os.Remove(f); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// ApplyReplacedPrompts puts the system admin's prompts in the packs. It
// runs at startup too: a restored backup or a newly installed pack has the
// original again.
func ApplyReplacedPrompts() error {
	root := ReplacedPromptsRoot()
	if !isDir(root) {
		return nil
	}
	return filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		live, orig := filepath.Join(PromptsRoot, rel), filepath.Join(originalPrompts(), rel)
		want, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		have, err := os.ReadFile(live)
		if err != nil || bytes.Equal(have, want) {
			return nil // the pack isn't here, or it's done
		}
		// The first time, what's there is the pack's own. Later, it's the
		// replacement before this one, unless the pack was installed again.
		if !isFile(orig) {
			if err := writeFile(orig, have); err != nil {
				return err
			}
		}
		return writeFile(live, want)
	})
}

func writeFile(p string, b []byte) error {
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	tmp := filepath.Join(filepath.Dir(p), ".new-"+filepath.Base(p))
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
