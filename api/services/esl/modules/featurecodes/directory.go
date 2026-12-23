package featurecodes

import (
	"callsign/models"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

// Dial-by-name directory (directory.dial, *411 by default). FreeSWITCH's
// mod_directory isn't part of this build, so the search runs here, with
// its stock English prompts: the caller spells part of a name on the
// keypad, hears each match and presses 1 to be put through.

const (
	dirMinDigits  = 3 // letters needed before searching
	dirMaxResults = 9 // more than this asks for more letters
	dirAttempts   = 3 // searches before giving up
	dirSounds     = "directory/"
)

// dirEntry is one person in the directory.
type dirEntry struct {
	First, Last, Ext string
	SayExt           bool
}

func (e dirEntry) name() string { return strings.TrimSpace(e.First + " " + e.Last) }

// keypad maps letters to the keys they're printed on.
var keypad = func() map[rune]byte {
	m := map[rune]byte{}
	for key, letters := range []string{2: "abc", 3: "def", 4: "ghi", 5: "jkl", 6: "mno", 7: "pqrs", 8: "tuv", 9: "wxyz"} {
		for _, r := range letters {
			m[r] = byte('0' + key)
		}
	}
	return m
}()

// keypadDigits spells s on the keypad, skipping anything that isn't a
// letter or digit ("O'Neil" → 6635).
func keypadDigits(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if d, ok := keypad[r]; ok {
			b.WriteByte(d)
		} else if r >= '0' && r <= '9' {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// directoryEntries lists the tenant's enabled extensions that are in the
// directory and have a name: the directory first and last name, or else
// the caller ID name split into first word and the rest.
func directoryEntries(exts []models.Extension) []dirEntry {
	var out []dirEntry
	for _, x := range exts {
		if !x.Enabled || !x.DirectoryVisible {
			continue
		}
		first, last := strings.TrimSpace(x.DirectoryFirstName), strings.TrimSpace(x.DirectoryLastName)
		if first == "" && last == "" {
			if f := strings.Fields(x.EffectiveCallerIDName); len(f) > 0 {
				first, last = f[0], strings.Join(f[1:], " ")
			}
		}
		// Placeholder names ("Extension 1001") aren't searchable people.
		if first == "" && last == "" || strings.EqualFold(first, "Extension") && last == x.Extension {
			continue
		}
		out = append(out, dirEntry{First: first, Last: last, Ext: x.Extension, SayExt: x.DirectoryExtenVisible})
	}
	return out
}

// searchDirectory returns the entries whose first or last name (as by
// says: "first", "last" or "either") starts with digits on the keypad,
// sorted by last name, then first name.
func searchDirectory(entries []dirEntry, digits, by string) []dirEntry {
	var out []dirEntry
	for _, e := range entries {
		first := strings.HasPrefix(keypadDigits(e.First), digits)
		last := strings.HasPrefix(keypadDigits(e.Last), digits)
		if by == "first" && first || by == "last" && last || by != "first" && by != "last" && (first || last) {
			out = append(out, e)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := strings.ToLower(out[i].Last+" "+out[i].First), strings.ToLower(out[j].Last+" "+out[j].First)
		if a != b {
			return a < b
		}
		return out[i].Ext < out[j].Ext
	})
	return out
}

func handleDirectory(ctx *ExecutionContext) {
	var exts []models.Extension
	ctx.DB.Where("tenant_id = ?", ctx.TenantID).Order("extension").Find(&exts)
	entries := directoryEntries(exts)
	if len(entries) == 0 {
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "The directory is empty", "no extension has a name")
		ctx.Conn.Execute("playback", dirSounds+"dir-no_matching_results.wav", true)
		return
	}
	by := ctx.Params["search_by"]
	intro := dirSounds + "dir-enter_person_first_or_last.wav"
	switch by {
	case "first", "last":
		intro = "file_string://" + dirSounds + "dir-enter_person.wav!" + dirSounds + "dir-" + by + "_name.wav"
	}

	for attempt := 0; attempt < dirAttempts; attempt++ {
		digits := ctx.readDigits(intro, 1, 10, 6000)
		switch {
		case digits == "":
			continue
		case len(digits) < dirMinDigits:
			ctx.Conn.Execute("playback", "file_string://"+dirSounds+"dir-specify_mininum.wav!digits/"+strconv.Itoa(dirMinDigits)+".wav!"+dirSounds+"dir-letters_of_person_name.wav", true)
			continue
		}
		found := searchDirectory(entries, digits, by)
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepKey,
			"Searched the directory for "+digits, fmt.Sprintf("%d found", len(found)))
		switch {
		case len(found) == 0:
			ctx.Conn.Execute("playback", dirSounds+"dir-no_matching_results.wav", true)
			continue
		case len(found) > dirMaxResults:
			ctx.Conn.Execute("playback", dirSounds+"dir-too_many_result.wav", true)
			continue
		}
		if e, ok := ctx.browseDirectory(found); ok {
			models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepKey,
				fmt.Sprintf("Chose %s (%s)", e.name(), e.Ext), "from the directory")
			ctx.transferTo(e.Ext)
			return
		}
		attempt = -1 // "*" or the end of the list: a fresh search
		if ctx.hungUp() {
			return
		}
	}
	ctx.Conn.Execute("playback", "voicemail/vm-goodbye.wav", true)
}

// browseDirectory reads the results one by one: 1 picks the one read, 6
// (or no key) goes to the next, 4 back, * starts a new search.
func (ctx *ExecutionContext) browseDirectory(found []dirEntry) (dirEntry, bool) {
	press := func(file, key string) string {
		return dirSounds + file + "!voicemail/vm-press.wav!digits/" + key + ".wav"
	}
	menu := "file_string://" + strings.Join([]string{
		press("dir-to_select_entry.wav", "1"),
		press("dir-for_next.wav", "6"),
		press("dir-for_prev.wav", "4"),
		press("dir-start_new_search.wav", "star"),
	}, "!")
	for i := 0; i < len(found) && !ctx.hungUp(); {
		e := found[i]
		ctx.Conn.Execute("playback", "file_string://"+dirSounds+"dir-result_number.wav!digits/"+strconv.Itoa(i+1)+".wav", true)
		ctx.sayText(e.name())
		if e.SayExt {
			ctx.Conn.Execute("playback", dirSounds+"dir-at_extension.wav", true)
			ctx.Conn.Execute("say", "en number iterated "+e.Ext, true)
		}
		switch ctx.readDigits(menu, 1, 1, 5000) {
		case "1":
			return e, true
		case "4":
			if i > 0 {
				i--
			}
		case "*":
			return dirEntry{}, false
		default: // 6 or nothing
			i++
		}
	}
	ctx.Conn.Execute("playback", dirSounds+"dir-no_more_results.wav", true)
	return dirEntry{}, false
}

// readDigits plays prompt and reads min..max digits ended by #.
func (ctx *ExecutionContext) readDigits(prompt string, min, max, timeoutMS int) string {
	ev, err := ctx.Conn.Execute("read",
		fmt.Sprintf("%d %d %s fc_digits %d #", min, max, prompt, timeoutMS), true)
	if err != nil || ev == nil {
		return ""
	}
	return ev.Get("Variable_fc_digits")
}

// sayText speaks text with Flite, from the TTS cache when it can.
func (ctx *ExecutionContext) sayText(text string) {
	text = spokenText(text)
	if text == "" {
		return
	}
	if m := ctx.Service.Manager(); m != nil && m.TTS != nil {
		if file := m.TTS.PlaybackCommand(text, "flite", "kal"); file != "" {
			ctx.Conn.Execute("playback", file, true)
			return
		}
	}
	ctx.Conn.Execute("speak", "flite|kal|"+text, true)
}

// spokenText makes text safe to pass to speak: one line, no control
// characters (a receiver's answer can be spoken), and no "|", which
// separates speak's arguments.
func spokenText(text string) string {
	text = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 || r == '|' {
			return ' '
		}
		return r
	}, text)
	return strings.Join(strings.Fields(text), " ")
}

// hungUp reports whether the caller has gone.
func (ctx *ExecutionContext) hungUp() bool {
	ev, err := ctx.Conn.Execute("set", "fc_alive=1", true)
	return err != nil || ev == nil
}
