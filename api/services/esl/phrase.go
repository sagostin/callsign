package esl

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

// Phrases (models.AudioPhrase) are played as one list of files, so a key
// pressed during any piece counts, as it does during a recording.

// Sound is what to play for an audio reference, "" when there's nothing. A
// phrase is put together for this call: value gives what its names stand
// for (nil: nothing does).
func (m *Manager) Sound(c *Call, tenantID uint, ref string, value func(name string) string) string {
	if !strings.HasPrefix(ref, models.AudioRefPhrase) {
		return models.ResolveIVRAudio(m.DB, tenantID, ref)
	}
	p, err := models.PhraseByRef(m.DB, tenantID, ref)
	if err != nil {
		log.WithFields(log.Fields{"tenant_id": tenantID, "phrase": ref}).Warn("A phrase isn't played: ", err)
		return ""
	}
	return m.phrase(c, tenantID, p.Pieces, value)
}

// PreviewPhrase is what a call in the tenant's language would play, without
// a call.
func (m *Manager) PreviewPhrase(tenantID uint, pack string, pieces []models.PhrasePiece, value func(name string) string) string {
	c := &Call{tenantID: tenantID, pack: pack, ask: func(cmd string) string {
		out, err := m.API(cmd)
		if err != nil {
			return ""
		}
		return strings.TrimSpace(out)
	}}
	return c.localPrompts(m.phrase(c, tenantID, pieces, value))
}

// PromptArg is a sound as an argument of play_and_get_digits, which splits its
// arguments on spaces. One that can't be a single argument is played first.
func (c *Call) PromptArg(file string) string {
	if strings.HasPrefix(file, "file_string://") && strings.Contains(file, " ") {
		file = "'" + file + "'" // a phrase, which has no quotes in it
	}
	if file == "" || strings.ContainsAny(file, " \t") && !strings.HasPrefix(file, "'file_string:") && !strings.HasPrefix(file, "'tts:") {
		if file != "" {
			c.Execute("playback", file, true)
		}
		return "silence_stream://250"
	}
	return file
}

func (m *Manager) phrase(c *Call, tenantID uint, pieces []models.PhrasePiece, value func(name string) string) string {
	parts := make([][]string, len(pieces))
	loc := models.TenantLocation(m.DB, tenantID)
	say := func(voice, text string) []string {
		p := m.TTS.Say(tenantID, voice, listSafe(text))
		if p.Text == "" {
			return nil
		}
		if p.Path != "" {
			return []string{p.Path}
		}
		return []string{"tts://flite|" + p.Voice + "|" + p.Text}
	}
	// A provider's new audio takes a moment: ask for all of it at once.
	var wg sync.WaitGroup
	for i, p := range pieces {
		switch p.Type {
		case models.PhraseSound:
			if f := models.ResolveIVRAudio(m.DB, tenantID, p.Sound); f != "" {
				parts[i] = []string{f}
			}
		case models.PhrasePause:
			parts[i] = []string{fmt.Sprintf("silence_stream://%d", p.MS)}
		case models.PhraseText:
			wg.Add(1)
			go func() {
				defer wg.Done()
				parts[i] = say(models.StepVoice(p.Voice), models.FillPhrase(p.Text, value))
			}()
		case models.PhraseValue:
			v := strings.TrimSpace(models.FillPhrase(p.Value, func(name string) string {
				if name == models.PhraseNow {
					return fmt.Sprint(time.Now().Unix())
				}
				if value == nil {
					return ""
				}
				return value(name)
			}))
			if v == "" {
				continue
			}
			// What can't be read in the format it's meant for is read as it is.
			if parts[i] = c.sayFiles(v, p.Format, loc); parts[i] == nil {
				wg.Add(1)
				go func() { defer wg.Done(); parts[i] = say("", v) }()
			}
		}
	}
	wg.Wait()
	var list []string
	for _, p := range parts {
		list = append(list, p...)
	}
	if len(list) == 0 {
		return ""
	}
	return "file_string://" + strings.Join(list, "!")
}

// listSafe is text without what separates or quotes the files of a list.
func listSafe(text string) string {
	return strings.NewReplacer("!", ".", "'", "\u2019", `\`, " ", `"`, "").Replace(text)
}

var (
	wholeNumber = regexp.MustCompile(`^-?[0-9]{1,12}$`)
	moneyAmount = regexp.MustCompile(`^-?[0-9]{1,12}(\.[0-9]{1,2})?$`)
	notDigits   = regexp.MustCompile(`[^0-9]`)
	notSpelled  = regexp.MustCompile(`[^A-Za-z0-9]`)
)

// sayFiles is the recorded sounds that read a value, in the call's
// language; nil when the value doesn't suit the format.
func (c *Call) sayFiles(v, format string, loc *time.Location) []string {
	plain := strings.NewReplacer(",", "", " ", "", "$", "").Replace(v)
	switch format {
	case models.SayDigits:
		if d := notDigits.ReplaceAllString(v, ""); d != "" && !regexp.MustCompile(`[A-Za-z]`).MatchString(v) {
			return c.sayList("number iterated " + d)
		}
	case models.SayNumber:
		if wholeNumber.MatchString(plain) {
			return c.sayList("number pronounced " + plain)
		}
	case models.SayCurrency:
		if moneyAmount.MatchString(plain) {
			return c.sayList("currency pronounced " + plain)
		}
	case models.SaySpelled:
		if s := notSpelled.ReplaceAllString(v, ""); s != "" && len(s) <= 64 {
			return c.sayList("name_spelled iterated " + strings.ToLower(s))
		}
	case models.SayDate, models.SayTime, models.SayDateTime:
		t, ok := models.ParseSayTime(v, loc)
		if !ok {
			return nil
		}
		// FreeSWITCH reads a moment in its own time zone: give it the one
		// whose clock there shows what the tenant's shows.
		epoch := c.api("strepoch " + t.Format("2006-01-02 15:04:05"))
		if !wholeNumber.MatchString(epoch) {
			return nil
		}
		kind := map[string]string{models.SayDate: "current_date", models.SayTime: "current_time", models.SayDateTime: "current_date_time"}[format]
		return c.sayList(kind + " pronounced " + epoch)
	}
	return nil
}

// sayList is what "say <rest>" would play, as say does it (language.go).
func (c *Call) sayList(rest string) []string {
	ask := func(module string) []string {
		list, ok := strings.CutPrefix(c.api("say_string "+module+".wav "+module+" "+rest), "file_string://")
		if !ok || list == "" {
			return nil
		}
		return strings.Split(list, "!")
	}
	if c.pack == "" {
		return ask("en")
	}
	if m := c.sayModule(); m != "" {
		files := ask(m)
		for _, f := range files {
			if strings.HasSuffix(f, ".wav") && !models.PackHasPrompt(c.tenantID, c.pack, f) {
				files = nil
				break
			}
		}
		if files != nil {
			return files
		}
	}
	if f := strings.Fields(rest); f[0] == "number" {
		if p := "digits/" + f[2] + ".wav"; f[1] == "pronounced" && models.PackHasPrompt(c.tenantID, c.pack, p) {
			return []string{p}
		}
		if s, ok := strings.CutPrefix(spelled(f[2]), "file_string://"); ok {
			return strings.Split(s, "!")
		}
	}
	// In English from start to end, rather than half and half.
	files := ask("en")
	for i, f := range files {
		files[i] = filepath.Join(models.PromptsRoot, models.EnglishPack, f)
	}
	return files
}
