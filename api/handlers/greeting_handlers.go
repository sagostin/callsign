package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"callsign/services/audio"
	"callsign/services/speech"
	"callsign/services/transcription"
	"callsign/services/tts"
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	"gorm.io/gorm"
)

// =====================
// Voices
// =====================

// fliteVoices are the built-in voices, on our servers. "default", saved in
// older greetings, is the first.
var fliteVoices = []fiber.Map{
	{"provider": "flite", "voice_id": "slt", "name": "Woman, American", "language": "en-US", "gender": "female"},
	{"provider": "flite", "voice_id": "rms", "name": "Man, American", "language": "en-US", "gender": "male"},
	{"provider": "flite", "voice_id": "awb", "name": "Man, Scottish", "language": "en-GB", "gender": "male"},
	{"provider": "flite", "voice_id": "kal", "name": "Man, robotic", "language": "en-US", "gender": "male"},
}

// providerKey is how the greeting pages name a voice provider: "flite",
// or "profile:<id>" for a speech profile that speaks.
func providerKey(id uint) string { return "profile:" + strconv.FormatUint(uint64(id), 10) }

// ListTTSVoices: GET /api/greetings/voices: the voices this tenant can
// use, built-in and from its speech profiles that speak.
func (h *Handler) ListTTSVoices(c *fiber.Ctx) error {
	tenantID, shared := audioOwner(c)
	if tenantID == 0 && !shared {
		tenantID = middleware.GetTenantID(c)
	}
	voices := append([]fiber.Map{}, fliteVoices...)
	providers := []fiber.Map{{"id": "flite", "name": "Built-in voice", "destination": "our servers", "available": true}}
	ctx, cancel := context.WithTimeout(c.Context(), 15*time.Second)
	defer cancel()
	for _, p := range transcription.SpeakingProfiles(h.DB, tenantID) {
		key := providerKey(p.ID)
		providers = append(providers, fiber.Map{"id": key, "name": p.Name, "format": p.Format,
			"destination": speech.Host(&p), "own": p.TenantID != nil, "available": true, "usual": speech.VoiceFor(&p, ""),
			"max_chars": speech.SpeakFormats[p.Format].MaxChars})
		for _, v := range speech.Voices(ctx, &p) {
			voices = append(voices, fiber.Map{"provider": key, "voice_id": v.ID, "name": v.Name, "gender": v.Gender})
		}
	}
	// "profile:3|" is a provider's usual voice: say which that is.
	def := models.SpokenVoice(h.DB, tenantID)
	if id, name, ok := models.SplitVoice(def); ok && id != 0 && name == "" {
		if p, err := transcription.SpeakingProfile(h.DB, tenantID, id); err == nil {
			def += speech.VoiceFor(p, "")
		} else {
			def = models.BuiltinVoice
		}
	}
	out := fiber.Map{"data": voices, "providers": providers, "default": def}
	if limit := models.SpokenLimit(h.DB, tenantID); tenantID != 0 && limit > 0 {
		used, _ := models.SpokenCharacters(h.DB, tenantID, time.Now())
		out["spoken"] = fiber.Map{"used": used, "limit": limit}
	}
	return c.JSON(out)
}

// greetingVoice checks a greeting's voice provider: "flite" (or empty),
// "profile:<id>", or an old format name, which takes the tenant's first
// profile in that format. It sets the script's provider and profile.
func (h *Handler) greetingVoice(script *models.GreetingScript, tenantID uint, provider string) error {
	provider = strings.TrimSpace(provider)
	switch {
	case provider == "" || provider == "flite":
		script.Provider, script.ProfileID = "flite", nil
		return nil
	case strings.HasPrefix(provider, "profile:"):
		id, err := strconv.ParseUint(strings.TrimPrefix(provider, "profile:"), 10, 32)
		if err != nil {
			return transcription.ErrNoSpeaker
		}
		p, err := transcription.SpeakingProfile(h.DB, tenantID, uint(id))
		if err != nil {
			return err
		}
		script.Provider, script.ProfileID = models.TTSProvider(p.Format), &p.ID
		return nil
	}
	p, err := transcription.SpeakingProfileOfFormat(h.DB, tenantID, provider)
	if err != nil {
		return err
	}
	script.Provider, script.ProfileID = models.TTSProvider(p.Format), &p.ID
	return nil
}

// maxGreetingChars is the longest greeting text saved.
const maxGreetingChars = 5000

func greetingTextOK(text string) string {
	if len([]rune(text)) > maxGreetingChars {
		return fmt.Sprintf("The text is limited to %d characters", maxGreetingChars)
	}
	return ""
}

// =====================
// User Greeting Handlers (Voicemail)
// =====================

// ListUserGreetings returns the current user's greeting scripts
func (h *Handler) ListUserGreetings(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var scripts []models.GreetingScript
	if err := h.ownGreetings(claims).Order("updated_at DESC").Find(&scripts).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch greetings"})
	}

	type greeting struct {
		models.GreetingScript
		Active bool `json:"active"` // callers hear it
	}
	box := h.greetingBox(claims)
	list := make([]greeting, len(scripts))
	for i, g := range scripts {
		list[i] = greeting{g, box != nil && g.FilePath != "" && g.FilePath == box.GreetingPath}
	}
	return c.JSON(fiber.Map{"data": list})
}

// ownGreetings are the greetings of whoever is signed in. People who sign in
// with their extension have no user, so theirs go by the extension.
func (h *Handler) ownGreetings(claims *middleware.Claims) *gorm.DB {
	q := h.DB.Where("extension_id IS NULL AND user_id = ? AND user_id <> 0", claims.UserID)
	if claims.ExtensionID != nil {
		q = h.DB.Where("extension_id = ?", *claims.ExtensionID)
	}
	if claims.TenantID != nil {
		q = q.Where("tenant_id = ?", *claims.TenantID)
	}
	return q
}

// greetingBox is the voicemail box of whoever is signed in, nil if none.
func (h *Handler) greetingBox(claims *middleware.Claims) *models.VoicemailBox {
	if claims.TenantID == nil {
		return nil
	}
	number := h.ownMailbox(claims, *claims.TenantID)
	if number == "" {
		return nil
	}
	var box models.VoicemailBox
	if h.DB.Where("extension = ? AND tenant_id = ?", number, *claims.TenantID).First(&box).Error != nil {
		return nil
	}
	return &box
}

// CreateUserGreeting creates a user's voicemail greeting
func (h *Handler) CreateUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	var input struct {
		Name       string  `json:"name"`
		ScriptText string  `json:"script_text"`
		Provider   string  `json:"provider"`
		VoiceID    string  `json:"voice_id"`
		Speed      float64 `json:"speed"`
		Language   string  `json:"language"`
		Use        bool    `json:"use"` // callers hear it from now on
	}

	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid input"})
	}

	if strings.TrimSpace(input.ScriptText) == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Script text is required"})
	}

	if input.Name == "" {
		input.Name = "Voicemail Greeting"
	}
	if input.Provider == "" {
		input.Provider = "flite"
	}
	if input.VoiceID == "" {
		input.VoiceID = "default"
	}
	if input.Speed == 0 {
		input.Speed = 1.0
	}
	if input.Language == "" {
		input.Language = "en-US"
	}

	userID := claims.UserID
	script := models.GreetingScript{
		TenantID:    claims.TenantID,
		UserID:      &userID,
		ExtensionID: claims.ExtensionID,
		Name:        input.Name,
		ScriptText:  input.ScriptText,
		Category:    "voicemail",
		VoiceID:     input.VoiceID,
		Speed:       input.Speed,
		Pitch:       1.0,
		Language:    input.Language,
		Status:      models.GreetingStatusDraft,
	}
	if msg := greetingTextOK(input.ScriptText); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if err := h.greetingVoice(&script, greetingTenant(&script), input.Provider); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
	}

	if err := h.DB.Create(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to create greeting"})
	}

	// Auto-generate
	var tenantID uint
	if claims.TenantID != nil {
		tenantID = *claims.TenantID
	}
	h.generateGreetingAudio(&script, tenantID)
	h.DB.Save(&script)
	used := false
	if input.Use && script.Status == models.GreetingStatusReady {
		if box := h.greetingBox(claims); box != nil {
			used = h.useGreeting(box, script.FilePath) == nil
		}
	}

	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": script, "active": used})
}

// UpdateUserGreeting updates a user greeting
func (h *Handler) UpdateUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.ownGreetings(claims).Where("id = ?", id).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Greeting not found"})
	}

	var input struct {
		Name       string  `json:"name"`
		ScriptText string  `json:"script_text"`
		Provider   string  `json:"provider"`
		VoiceID    string  `json:"voice_id"`
		Speed      float64 `json:"speed"`
		Language   string  `json:"language"`
		Regenerate bool    `json:"regenerate"`
	}

	if err := c.BodyParser(&input); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid input"})
	}

	if input.Name != "" {
		script.Name = input.Name
	}
	if input.ScriptText != "" {
		script.ScriptText = input.ScriptText
	}
	if input.Provider != "" {
		if err := h.greetingVoice(&script, greetingTenant(&script), input.Provider); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": err.Error()})
		}
	}
	if msg := greetingTextOK(script.ScriptText); msg != "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	if input.VoiceID != "" {
		script.VoiceID = input.VoiceID
	}
	if input.Speed > 0 {
		script.Speed = input.Speed
	}
	if input.Language != "" {
		script.Language = input.Language
	}

	if input.Regenerate {
		var tenantID uint
		if claims.TenantID != nil {
			tenantID = *claims.TenantID
		}
		h.generateGreetingAudio(&script, tenantID)
	}

	if err := h.DB.Save(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to update greeting"})
	}

	return c.JSON(fiber.Map{"data": script})
}

// DeleteUserGreeting deletes a user's greeting
func (h *Handler) DeleteUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.ownGreetings(claims).Where("id = ?", id).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Greeting not found"})
	}

	if by := models.UsedBy(models.RulesPlaying(h.DB, greetingTenant(&script), fmt.Sprintf("greeting:%d", script.ID))); by != "" {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("%s is played by %s. Choose another greeting there first", script.Name, by)})
	}
	if err := h.DB.Delete(&script).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete greeting"})
	}
	// A mailbox that played it goes back to the standard greeting.
	if script.FilePath != "" {
		if box := h.greetingBox(claims); box != nil && box.GreetingPath == script.FilePath {
			h.resetGreeting(box)
		}
		os.Remove(script.FilePath)
	}

	return c.JSON(fiber.Map{"message": "Greeting deleted successfully"})
}

// ActivateUserGreeting sets a greeting as the active voicemail greeting
func (h *Handler) ActivateUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.ownGreetings(claims).Where("id = ?", id).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Greeting not found"})
	}

	if script.Status != models.GreetingStatusReady || script.FilePath == "" {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Greeting audio is not ready"})
	}

	box := h.greetingBox(claims)
	if box == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "You have no voicemail box"})
	}
	if err := h.useGreeting(box, script.FilePath); err != nil {
		h.logError("GREETINGS", "ActivateUserGreeting: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The greeting couldn't be used"})
	}

	return c.JSON(fiber.Map{
		"message": "Greeting activated as voicemail greeting",
		"data":    script,
	})
}

// useGreeting makes a file the greeting a mailbox's callers hear.
func (h *Handler) useGreeting(box *models.VoicemailBox, path string) error {
	old := box.GreetingPath
	if err := h.DB.Model(box).Updates(map[string]interface{}{"greeting_path": path, "greeting_type": "custom"}).Error; err != nil {
		return err
	}
	if old != path {
		models.DropGreetingFile(h.DB, old)
	}
	return nil
}

// ListenToGreeting: POST /api/user/greetings/listen {voice, text}: a
// greeting as callers will hear it, before it's made.
func (h *Handler) ListenToGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil || claims.TenantID == nil {
		return noTenant(c)
	}
	return h.listen(c, *claims.TenantID)
}

// StreamUserGreeting streams a user's generated greeting audio
func (h *Handler) StreamUserGreeting(c *fiber.Ctx) error {
	claims := middleware.GetClaims(c)
	if claims == nil {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Not authenticated"})
	}

	id, _ := strconv.Atoi(c.Params("id"))
	var script models.GreetingScript
	if err := h.ownGreetings(claims).Where("id = ?", id).First(&script).Error; err != nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Greeting not found"})
	}

	if script.FilePath == "" || script.Status != models.GreetingStatusReady {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "No audio file generated"})
	}

	if _, err := os.Stat(script.FilePath); os.IsNotExist(err) {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Audio file not found on disk"})
	}

	c.Set("Content-Type", "audio/wav")
	c.Set("Content-Disposition", fmt.Sprintf("inline; filename=\"%s\"", script.FileName))
	return c.SendFile(script.FilePath)
}

// =====================
// Audio Generation Core
// =====================

// generateGreetingAudio synthesizes audio from script text using the configured TTS engine.
// Updates the script in-place with file path, status, etc.
func (h *Handler) generateGreetingAudio(script *models.GreetingScript, tenantID uint) {
	script.Status = models.GreetingStatusGenerating
	script.Error = ""

	// Build output path
	storageRoot := h.Config.MediaBasePath
	if storageRoot == "" {
		storageRoot = "/usr/share/freeswitch/sounds"
	}

	var greetingsDir string
	if tenantID > 0 {
		greetingsDir = filepath.Join(storageRoot, "tenants", strconv.FormatUint(uint64(tenantID), 10), "greetings")
	} else {
		greetingsDir = filepath.Join(storageRoot, "greetings")
	}

	if err := os.MkdirAll(greetingsDir, 0755); err != nil {
		script.Status = models.GreetingStatusError
		script.Error = fmt.Sprintf("Failed to create directory: %v", err)
		return
	}

	// Generate unique filename
	fileName := fmt.Sprintf("%s.wav", uuid.New().String()[:12])
	outPath := filepath.Join(greetingsDir, fileName)

	if err := h.synthesizeGreeting(script, tenantID, outPath); err != nil {
		script.Status = models.GreetingStatusError
		script.Error = err.Error()
		os.Remove(outPath)
		return
	}

	// Get file info
	info, statErr := os.Stat(outPath)
	if statErr != nil {
		script.Status = models.GreetingStatusError
		script.Error = fmt.Sprintf("Generated file not found: %v", statErr)
		return
	}

	// Mailboxes that play it follow it to its new file.
	if script.FilePath != "" && script.FilePath != outPath {
		h.DB.Model(&models.VoicemailBox{}).Where("tenant_id = ? AND greeting_path = ?", tenantID, script.FilePath).Update("greeting_path", outPath)
		os.Remove(script.FilePath)
	}

	now := time.Now()
	script.FilePath = outPath
	script.FileName = fileName
	script.FileSize = info.Size()
	script.GeneratedAt = &now
	script.Status = models.GreetingStatusReady
}

// greetingTenant is the tenant a greeting belongs to (0 if none).
func greetingTenant(g *models.GreetingScript) uint {
	if g.TenantID != nil {
		return *g.TenantID
	}
	return 0
}

// synthesizeGreeting speaks a greeting into outPath: through its speech
// profile, checked again now since the tenant's rules may have changed,
// or with Flite.
func (h *Handler) synthesizeGreeting(script *models.GreetingScript, tenantID uint, outPath string) error {
	if script.ProfileID == nil && script.Provider != "" && script.Provider != "flite" {
		// Saved before profiles: the tenant's first profile in that format.
		if err := h.greetingVoice(script, tenantID, string(script.Provider)); err != nil {
			return err
		}
	}
	src, err := h.speakToFile(context.Background(), tenantID, script.ProfileID, script.ScriptText, script.VoiceID, script.Speed)
	if err != nil {
		return err
	}
	defer os.Remove(src)
	secs, err := audio.Convert(context.Background(), src, audio.Out{Path: outPath, Rate: audio.VoiceRate})
	script.Duration = secs
	return err
}

// speakToFile has a voice say text and returns the file it's in, for the
// caller to convert and remove.
func (h *Handler) speakToFile(ctx context.Context, tenantID uint, profileID *uint, text, voice string, speed float64) (string, error) {
	if profileID == nil {
		return h.switchSpeak(ctx, text, voice)
	}
	p, err := transcription.SpeakingProfile(h.DB, tenantID, *profileID)
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, time.Duration(p.TimeoutSec+5)*time.Second)
	defer cancel()
	var sound []byte
	if s := h.speaker(); s != nil {
		// What was listened to first isn't made, or counted, again.
		if voice == "default" {
			voice = ""
		}
		var made string
		if made, err = s.RenderNow(ctx, tenantID, providerKey(p.ID)+"|"+voice, text, speed); err == nil {
			sound, err = os.ReadFile(made)
		}
	} else {
		sound, err = tts.Speak(ctx, h.DB, tenantID, p, text, voice, speed)
	}
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp("", "callsign-spoken-*.wav")
	if err != nil {
		return "", err
	}
	_, err = f.Write(sound)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.Remove(f.Name())
		return "", err
	}
	return f.Name(), nil
}

// spokenDir is where FreeSWITCH writes what its voice says. Both have it,
// and FreeSWITCH may run as another user. A var so tests can move it.
var spokenDir = "/var/lib/freeswitch/spoken"

// maxSwitchChars is the longest text for the built-in voice, which speaks
// at the speed it's heard: about a minute and a half.
const maxSwitchChars = 1200

// spokenPoll is how often switchSpeak looks whether the voice is done.
var spokenPoll = 300 * time.Millisecond

var switchVoices = map[string]bool{"slt": true, "rms": true, "awb": true, "kal": true}

// switchSpeak has FreeSWITCH's own voice (mod_flite) say text, on a call to
// nobody that's recorded.
func (h *Handler) switchSpeak(ctx context.Context, text, voice string) (string, error) {
	if !switchVoices[voice] {
		voice = "slt"
	}
	// Line ends are pauses, and what's special to FreeSWITCH goes.
	var lines []string
	for _, l := range strings.Split(text, "\n") {
		l = strings.Join(strings.Fields(strings.Map(func(r rune) rune {
			if r < 32 || r == 127 || strings.ContainsRune("|$^{}\\\"`", r) {
				return ' '
			}
			if r == '\u2019' || r == '\u2018' {
				return '\''
			}
			return r
		}, l)), " ")
		if l == "" {
			continue
		}
		if !strings.ContainsAny(l[len(l)-1:], ".,;:!?") {
			l += "."
		}
		lines = append(lines, l)
	}
	if text = strings.Join(lines, " "); text == "" {
		return "", errors.New("there's no text to speak")
	}
	if len([]rune(text)) > maxSwitchChars+100 {
		return "", fmt.Errorf("the built-in voice says up to %d characters at a time", maxSwitchChars)
	}
	return h.switchRecord(ctx, [][2]string{{"spoken_text", text}}, "speak:flite|"+voice+"|${spoken_text}")
}

// switchRecord records what an application plays on a call to nobody. vars
// are set on the call first.
func (h *Handler) switchRecord(ctx context.Context, vars [][2]string, app string) (string, error) {
	if !fsConnected(h) {
		return "", errors.New("the phone system isn't connected")
	}
	if err := os.MkdirAll(spokenDir, 0o777); err != nil {
		return "", err
	}
	os.Chmod(spokenDir, 0o777) // whatever the umask was
	id := uuid.New().String()
	file := filepath.Join(spokenDir, id+".wav")
	failed := func(err error) (string, error) {
		os.Remove(file)
		h.sofiaAPI("uuid_kill " + id)
		return "", err
	}
	cmds := []string{"originate {rate=16000,process_cdr=false,origination_uuid=" + id + "}null/spoken &park()"}
	for _, v := range vars {
		cmds = append(cmds, "uuid_setvar "+id+" "+v[0]+" "+v[1])
	}
	cmds = append(cmds, "uuid_transfer "+id+" 'm:^:record_session:"+file+"^"+app+"^hangup' inline")
	for _, cmd := range cmds {
		if _, err := h.sofiaAPI(cmd); err != nil {
			return failed(errors.New("FreeSWITCH couldn't play it: " + err.Error()))
		}
	}
	for {
		select {
		case <-ctx.Done():
			return failed(errors.New("it took too long"))
		case <-time.After(spokenPoll):
		}
		out, err := h.sofiaAPI("uuid_exists " + id)
		if err != nil {
			return failed(err)
		}
		if strings.TrimSpace(out) != "true" {
			break
		}
	}
	if st, err := os.Stat(file); err != nil || st.Size() < 100 {
		return failed(errors.New("nothing was heard: is mod_flite loaded in FreeSWITCH?"))
	}
	return file, nil
}
