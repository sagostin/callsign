package handlers

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"math/big"
	"strings"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/events"
	"callsign/services/wakeup"

	"github.com/gofiber/fiber/v2"
)

// The public API's extensions and voicemail (INTEGRATIONS_DESIGN §8):
// read, rename, reset, and a mailbox's status, messages, PIN and greeting.

// errProblemSent is returned by helpers that have already written an
// error response; the handler turns it back into nil with done.
var errProblemSent = errors.New("problem response sent")

func problem(c *fiber.Ctx, status int, code, detail string) error {
	if err := middleware.Problem(c, status, code, detail); err != nil {
		return err
	}
	return errProblemSent
}

// done is a handler's result for a helper's error.
func done(err error) error {
	if errors.Is(err, errProblemSent) {
		return nil
	}
	return err
}

// keyExtensionTags is the tags the request's key is limited to (nil: every
// extension; empty: none, when the limits can't be read).
func keyExtensionTags(c *fiber.Ctx) []string {
	k := middleware.GetAPIKey(c)
	if k == nil || len(k.Constraints) == 0 {
		return nil
	}
	var cons models.APIKeyConstraints
	if json.Unmarshal(k.Constraints, &cons) != nil {
		return []string{}
	}
	if cons.Extensions == nil || len(cons.Extensions.Tags) == 0 {
		return nil
	}
	return cons.Extensions.Tags
}

// keyAllowsExtension reports whether the request's key may act on ext.
func keyAllowsExtension(c *fiber.Ctx, ext *models.Extension) bool {
	tags := keyExtensionTags(c)
	return tags == nil || ext.HasAnyTag(tags)
}

// v1LoadExtension finds one of the tenant's extensions the key may act on:
// 404 if there's none, 403 out_of_scope if the key's tags leave it out.
func (h *Handler) v1LoadExtension(c *fiber.Ctx, number string) (*models.Extension, error) {
	var ext models.Extension
	if h.DB.Where("tenant_id = ? AND extension = ?", middleware.GetTenantID(c), number).First(&ext).Error != nil {
		return nil, problem(c, 404, "not_found", "No such extension")
	}
	if !keyAllowsExtension(c, &ext) {
		return nil, problem(c, 403, "out_of_scope", "This key may not act on extension "+number)
	}
	return &ext, nil
}

// V1Extension is an extension as the public API shows it.
type V1Extension struct {
	Extension      string   `json:"extension"`
	DisplayName    string   `json:"display_name"`
	CallerIDName   string   `json:"caller_id_name"`
	Enabled        bool     `json:"enabled"`
	Tags           []string `json:"tags"`
	ClassOfService *string  `json:"class_of_service"`
	// Site is the name of its office, nil without one.
	Site         *string `json:"site"`
	DoNotDisturb bool    `json:"do_not_disturb"`
	Forwarding   bool    `json:"forwarding"`
	Voicemail    bool    `json:"voicemail"`
}

func (h *Handler) v1ExtensionOf(e *models.Extension, cos map[uint]string) V1Extension {
	tags := e.Tags
	if tags == nil {
		tags = []string{}
	}
	acts := models.WithLocks(h.DB, e)
	voicemail, _ := models.VoicemailOn(h.DB, e)
	v := V1Extension{Extension: e.Extension, DisplayName: strings.TrimSpace(e.DirectoryFirstName + " " + e.DirectoryLastName),
		CallerIDName: e.EffectiveCallerIDName, Enabled: e.Enabled, Tags: tags, DoNotDisturb: e.DoNotDisturb,
		Forwarding: acts.OwnForwards() || acts.FollowMeEnabled,
		Voicemail:  voicemail}
	if e.ClassOfServiceID != nil {
		if k, ok := cos[*e.ClassOfServiceID]; ok {
			v.ClassOfService = &k
		}
	}
	if s := models.SiteOf(h.DB, e); s != nil {
		v.Site = &s.Name
	}
	return v
}

func (h *Handler) cosKeys(tenantID uint) map[uint]string {
	var list []models.ClassOfService
	h.DB.Select("id", "key").Where("tenant_id = ?", tenantID).Find(&list)
	m := map[uint]string{}
	for _, c := range list {
		m[c.ID] = c.Key
	}
	return m
}

// V1ListExtensions lists the extensions the key may act on, by number;
// ?tag= narrows it.
func (h *Handler) V1ListExtensions(c *fiber.Ctx) error {
	tenantID := middleware.GetTenantID(c)
	q := h.DB.Model(&models.Extension{}).Where("tenant_id = ?", tenantID)
	if t := c.Query("tag"); t != "" {
		q = models.WhereTag(q, t)
	}
	var exts []models.Extension
	q.Order("extension").Limit(2000).Find(&exts)
	cos := h.cosKeys(tenantID)
	out := []V1Extension{}
	for i := range exts {
		if keyAllowsExtension(c, &exts[i]) {
			out = append(out, h.v1ExtensionOf(&exts[i], cos))
		}
	}
	return c.JSON(fiber.Map{"data": out})
}

// V1GetExtension is one extension.
func (h *Handler) V1GetExtension(c *fiber.Ctx) error {
	ext, err := h.v1LoadExtension(c, c.Params("ext"))
	if err != nil {
		return done(err)
	}
	return c.JSON(h.v1ExtensionOf(ext, h.cosKeys(ext.TenantID)))
}

// cleanV1Name is a directory or caller ID name from the API.
func cleanV1Name(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if len(s) > 60 {
		return "", false
	}
	for _, r := range s {
		if r < 32 || r == 127 || strings.ContainsRune(`"<>{}\|`, r) {
			return "", false
		}
	}
	return s, true
}

// V1RenameExtension sets an extension's directory and caller ID names
// (extensions:rename), and nothing else.
func (h *Handler) V1RenameExtension(c *fiber.Ctx) error {
	var b struct {
		DisplayName  *string `json:"display_name"`
		CallerIDName *string `json:"caller_id_name"`
	}
	if json.Unmarshal(c.Body(), &b) != nil || (b.DisplayName == nil && b.CallerIDName == nil) {
		return middleware.Problem(c, 400, "invalid_body", "Send display_name and/or caller_id_name")
	}
	ext, err := h.v1LoadExtension(c, c.Params("ext"))
	if err != nil {
		return done(err)
	}
	changed, err := h.renameExtension(c, ext, b.DisplayName, b.CallerIDName)
	if err != nil {
		return done(err)
	}
	if len(changed) > 0 {
		h.afterExtensionChange(ext)
		events.Publish(h.DB, ext.TenantID, events.ExtensionUpdated, map[string]interface{}{
			"extension": ext.Extension, "changed": changed, "display_name": strings.TrimSpace(ext.DirectoryFirstName + " " + ext.DirectoryLastName),
			"caller_id_name": ext.EffectiveCallerIDName}, events.Options{OrderKey: "extension:" + ext.Extension})
	}
	return c.JSON(h.v1ExtensionOf(ext, h.cosKeys(ext.TenantID)))
}

// renameExtension applies a rename to ext and saves it, returning what
// changed.
func (h *Handler) renameExtension(c *fiber.Ctx, ext *models.Extension, display, callerID *string) ([]string, error) {
	changed := []string{}
	if display != nil {
		n, ok := cleanV1Name(*display)
		if !ok {
			return nil, problem(c, 400, "invalid_name", "display_name is up to 60 characters, without quotes or brackets")
		}
		if n != strings.TrimSpace(ext.DirectoryFirstName+" "+ext.DirectoryLastName) {
			ext.DirectoryFirstName, ext.DirectoryLastName = n, ""
			changed = append(changed, "display_name")
		}
	}
	if callerID != nil {
		n, ok := cleanV1Name(*callerID)
		if !ok {
			return nil, problem(c, 400, "invalid_name", "caller_id_name is up to 60 characters, without quotes or brackets")
		}
		if n != ext.EffectiveCallerIDName {
			ext.EffectiveCallerIDName = n
			changed = append(changed, "caller_id_name")
		}
	}
	if len(changed) > 0 {
		if err := h.DB.Model(ext).Select("directory_first_name", "directory_last_name", "effective_caller_id_name").Updates(ext).Error; err != nil {
			return nil, problem(c, 500, "internal", "Couldn't save the extension")
		}
	}
	return changed, nil
}

// afterExtensionChange lets the phones and the directory see a change.
func (h *Handler) afterExtensionChange(ext *models.Extension) {
	h.refreshExtensionEndpoints(ext.TenantID, ext)
	h.flushTenantDirectory(ext.TenantID)
}

// ---- Voicemail ----

func (h *Handler) v1Mailbox(c *fiber.Ctx) (*models.Extension, *models.VoicemailBox, error) {
	ext, err := h.v1LoadExtension(c, c.Params("mailbox"))
	if err != nil {
		return nil, nil, err
	}
	var box models.VoicemailBox
	if h.DB.Where("tenant_id = ? AND extension = ?", ext.TenantID, ext.Extension).First(&box).Error != nil {
		return nil, nil, problem(c, 404, "not_found", "Extension "+ext.Extension+" has no mailbox")
	}
	return ext, &box, nil
}

// V1GetMailbox is a mailbox's status.
func (h *Handler) V1GetMailbox(c *fiber.Ctx) error {
	_, box, err := h.v1Mailbox(c)
	if err != nil {
		return done(err)
	}
	n, saved := box.Recount(h.DB)
	var last models.VoicemailMessage
	out := fiber.Map{"mailbox": box.Extension, "enabled": box.Enabled, "new_messages": n, "saved_messages": saved,
		"pin_set": box.Password != "", "custom_greeting": box.GreetingPath != "", "last_message_at": nil}
	if h.DB.Where("box_id = ?", box.ID).Order("created_at DESC").First(&last).Error == nil {
		out["last_message_at"] = last.CreatedAt
	}
	return c.JSON(out)
}

// clearMailbox deletes every message of a box, its files (unless a
// forwarded copy still uses one) and summaries, and puts the lamp out.
func (h *Handler) clearMailbox(box *models.VoicemailBox) int {
	var msgs []models.VoicemailMessage
	h.DB.Where("box_id = ?", box.ID).Find(&msgs)
	for i := range msgs {
		if h.DB.Delete(&msgs[i]).Error != nil {
			continue
		}
		models.DeleteSummaries(h.DB, models.AISourceVoicemail, msgs[i].ID)
		models.RemoveVoicemailFileIfUnused(h.DB, msgs[i].FilePath)
	}
	h.syncVoicemailBox(box.ID)
	return len(msgs)
}

// resetGreeting returns a box to the default greeting. The recording is
// deleted unless it's one of the user's saved greetings.
func (h *Handler) resetGreeting(box *models.VoicemailBox) bool {
	if box.GreetingPath == "" {
		return false
	}
	models.DropGreetingFile(h.DB, box.GreetingPath)
	h.DB.Model(box).Updates(map[string]interface{}{"greeting_path": "", "greeting_type": ""})
	h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension = ?", box.TenantID, box.Extension).Update("voicemail_file", "")
	box.GreetingPath = ""
	return true
}

// v1PIN is how the API sets a PIN.
type v1PIN struct {
	Value    *string `json:"value"`
	Pin      *string `json:"pin"` // PUT /pin's shorter form of value
	Generate bool    `json:"generate"`
	Clear    bool    `json:"clear"`
}

// generatePIN is a random PIN of the tenant's shortest length (at least
// 6), without repeated or consecutive digits.
func (h *Handler) generatePIN(tenantID uint) string {
	n := models.TenantSettingLayers(h.DB, tenantID).Voicemail(nil).PinMinLength
	if n < 6 {
		n = 6
	}
	for {
		b := make([]byte, n)
		for i := range b {
			d, _ := rand.Int(rand.Reader, big.NewInt(10))
			b[i] = byte('0' + d.Int64())
		}
		if !weakPIN(string(b)) {
			return string(b)
		}
	}
}

// weakPIN: one digit repeated, or a run up or down (123456, 987654).
func weakPIN(p string) bool {
	same, up, down := true, true, true
	for i := 1; i < len(p); i++ {
		same = same && p[i] == p[0]
		up = up && p[i] == p[i-1]+1
		down = down && p[i] == p[i-1]-1
	}
	return len(p) > 1 && (same || up || down)
}

// setPIN applies a v1PIN; it returns the generated PIN (if any) and
// whether anything was asked for.
func (h *Handler) setPIN(c *fiber.Ctx, ext *models.Extension, box *models.VoicemailBox, p v1PIN) (string, bool, error) {
	if p.Value == nil {
		p.Value = p.Pin
	}
	asked := 0
	for _, on := range []bool{p.Value != nil, p.Generate, p.Clear} {
		if on {
			asked++
		}
	}
	switch {
	case asked == 0:
		return "", false, nil
	case asked > 1:
		return "", false, problem(c, 400, "invalid_pin", "Give one of value, generate or clear")
	}
	pin, generated := "", ""
	switch {
	case p.Generate:
		pin = h.generatePIN(ext.TenantID)
		generated = pin
	case p.Value != nil:
		pin = strings.TrimSpace(*p.Value)
		for _, r := range pin {
			if r < '0' || r > '9' {
				return "", false, problem(c, 400, "invalid_pin", "The PIN must be digits")
			}
		}
		if pin == "" || len(pin) > 12 || weakPIN(pin) {
			return "", false, problem(c, 400, "invalid_pin", "Use 1 to 12 digits that aren't all the same or in a row")
		}
		if err := models.CheckVoicemailPIN(h.DB, ext.TenantID, pin); err != nil {
			return "", false, problem(c, 400, "invalid_pin", err.Error())
		}
	}
	// With no PIN the mailbox opens only from its own phone.
	h.DB.Model(ext).Update("voicemail_password", pin)
	h.DB.Model(box).Update("password", pin)
	ext.VoicemailPassword, box.Password = pin, pin
	return generated, true, nil
}

// V1ClearMailbox deletes all of a mailbox's messages.
func (h *Handler) V1ClearMailbox(c *fiber.Ctx) error {
	_, box, err := h.v1Mailbox(c)
	if err != nil {
		return done(err)
	}
	return c.JSON(fiber.Map{"deleted": h.clearMailbox(box)})
}

// V1SetMailboxPIN sets, generates or clears a mailbox's PIN. A generated
// PIN is returned this once.
func (h *Handler) V1SetMailboxPIN(c *fiber.Ctx) error {
	var p v1PIN
	if json.Unmarshal(c.Body(), &p) != nil {
		return middleware.Problem(c, 400, "invalid_body", "The body isn't valid JSON")
	}
	ext, box, err := h.v1Mailbox(c)
	if err != nil {
		return done(err)
	}
	gen, asked, err := h.setPIN(c, ext, box, p)
	if err != nil {
		return done(err)
	}
	if !asked {
		return middleware.Problem(c, 400, "invalid_pin", "Give pin, generate or clear")
	}
	out := fiber.Map{"pin_set": box.Password != ""}
	if gen != "" {
		out["pin"] = gen
	}
	return c.JSON(out)
}

// V1ResetGreeting returns a mailbox to the default greeting.
func (h *Handler) V1ResetGreeting(c *fiber.Ctx) error {
	_, box, err := h.v1Mailbox(c)
	if err != nil {
		return done(err)
	}
	return c.JSON(fiber.Map{"reset": h.resetGreeting(box)})
}

// ---- Reset ----

type v1ResetBody struct {
	ClearVoicemail       bool    `json:"clear_voicemail"`
	ResetGreeting        bool    `json:"reset_greeting"`
	PIN                  *v1PIN  `json:"pin"`
	ClearForward         bool    `json:"clear_forward"`
	ClearDND             bool    `json:"clear_dnd"`
	CancelScheduledCalls bool    `json:"cancel_scheduled_calls"`
	DisplayName          *string `json:"display_name"`
	CallerIDName         *string `json:"caller_id_name"`
	// ClassOfService: a key, or "" to remove it. Missing keeps it.
	ClassOfService *string `json:"class_of_service"`
}

// neededScopes is every scope the chosen options touch.
func (b v1ResetBody) neededScopes() []string {
	var s []string
	if b.ClearVoicemail || b.ResetGreeting || b.PIN != nil {
		s = append(s, "voicemail:manage")
	}
	if b.ClearForward || b.ClearDND || b.ClassOfService != nil {
		s = append(s, "extensions:state")
	}
	if b.CancelScheduledCalls {
		s = append(s, "schedules:write")
	}
	if b.DisplayName != nil || b.CallerIDName != nil {
		s = append(s, "extensions:rename")
	}
	return s
}

// V1ResetExtension resets an extension in one call (a hotel check-out or
// check-in, a hot desk handed over): what's cleared and set is chosen by
// the body, and needs every scope those options touch. It raises one
// extension.reset event listing what changed.
func (h *Handler) V1ResetExtension(c *fiber.Ctx) error {
	var b v1ResetBody
	if json.Unmarshal(c.Body(), &b) != nil {
		return middleware.Problem(c, 400, "invalid_body", "The body isn't valid JSON")
	}
	need := b.neededScopes()
	if len(need) == 0 {
		return middleware.Problem(c, 400, "nothing_to_do", "Choose at least one thing to reset")
	}
	if middleware.GetAPIKey(c) != nil {
		var missing []string
		for _, s := range need {
			if !middleware.HasScope(c, s) {
				missing = append(missing, s)
			}
		}
		if len(missing) > 0 {
			return middleware.Problem(c, 403, "insufficient_scope", "These options need "+strings.Join(missing, ", "))
		}
	}
	ext, err := h.v1LoadExtension(c, c.Params("ext"))
	if err != nil {
		return done(err)
	}
	// Check what can fail before changing anything.
	var cos *models.ClassOfService
	if b.ClassOfService != nil && *b.ClassOfService != "" {
		if cos, err = models.ClassOfServiceByKey(h.DB, ext.TenantID, *b.ClassOfService); err != nil {
			return middleware.Problem(c, 400, "invalid_class_of_service", "No class of service "+*b.ClassOfService)
		}
	}
	for _, n := range []*string{b.DisplayName, b.CallerIDName} {
		if n != nil {
			if _, ok := cleanV1Name(*n); !ok {
				return middleware.Problem(c, 400, "invalid_name", "Names are up to 60 characters, without quotes or brackets")
			}
		}
	}
	var box *models.VoicemailBox
	if b.ClearVoicemail || b.ResetGreeting || b.PIN != nil {
		var mb models.VoicemailBox
		if h.DB.Where("tenant_id = ? AND extension = ?", ext.TenantID, ext.Extension).First(&mb).Error != nil {
			return middleware.Problem(c, 409, "no_mailbox", "Extension "+ext.Extension+" has no mailbox")
		}
		box = &mb
	}

	before := *ext
	changed := []string{}
	out := fiber.Map{}
	if b.PIN != nil {
		gen, asked, err := h.setPIN(c, ext, box, *b.PIN)
		if err != nil {
			return done(err)
		}
		if asked {
			changed = append(changed, "pin")
			if gen != "" {
				out["pin"] = gen
			}
		}
	}
	if b.ClearVoicemail {
		n := h.clearMailbox(box)
		out["messages_deleted"] = n
		if n > 0 {
			changed = append(changed, "voicemail")
		}
	}
	if b.ResetGreeting && h.resetGreeting(box) {
		changed = append(changed, "greeting")
	}
	if b.DisplayName != nil || b.CallerIDName != nil {
		names, err := h.renameExtension(c, ext, b.DisplayName, b.CallerIDName)
		if err != nil {
			return done(err)
		}
		changed = append(changed, names...)
	}
	state := map[string]interface{}{}
	if b.ClearDND && ext.DoNotDisturb {
		off := *ext
		off.DoNotDisturb = false
		off.DNDSetElsewhere(true)
		state["do_not_disturb"], state["user_status"] = false, off.UserStatus
		changed = append(changed, "do_not_disturb")
	}
	if b.ClearForward && (ext.ForwardAllEnabled || ext.ForwardBusyEnabled != nil || ext.ForwardNoAnswerEnabled != nil ||
		ext.ForwardUserNotRegisteredEnabled != nil || ext.FollowMeEnabled || ext.ForwardAllDestination != "" ||
		ext.ForwardBusyDestination != "" || ext.ForwardNoAnswerDestination != "" || ext.ForwardUserNotRegisteredDestination != "") {
		fwd := map[string]interface{}{
			"forward_all_enabled": false, "forward_all_destination": "",
			"forward_busy_enabled": nil, "forward_busy_destination": "",
			"forward_no_answer_enabled": nil, "forward_no_answer_destination": "",
			"forward_user_not_registered_enabled": nil, "forward_user_not_registered_destination": "",
			"follow_me_enabled": false,
		}
		for k, v := range fwd {
			state[k] = v
		}
		changed = append(changed, "forwarding")
	}
	if b.ClassOfService != nil {
		var id *uint
		if cos != nil {
			id = &cos.ID
		}
		if (id == nil) != (ext.ClassOfServiceID == nil) || (id != nil && *id != *ext.ClassOfServiceID) {
			state["class_of_service_id"] = id
			changed = append(changed, "class_of_service")
		}
	}
	if len(state) > 0 {
		if err := h.DB.Model(&models.Extension{}).Where("id = ?", ext.ID).Updates(state).Error; err != nil {
			return middleware.Problem(c, 500, "internal", "Couldn't save the extension")
		}
		h.DB.First(ext, ext.ID)
		h.extensionLamps(&before, ext)
	}
	if b.CancelScheduledCalls {
		var calls []models.WakeupCall
		h.DB.Where("tenant_id = ? AND extension = ? AND status IN ?", ext.TenantID, ext.Extension,
			[]string{models.WakeupPending, models.WakeupActive, models.WakeupRinging}).Find(&calls)
		cancelled := 0
		for i := range calls {
			if wakeup.Cancel(h.DB, &calls[i]) == nil {
				cancelled++
			}
		}
		out["scheduled_calls_cancelled"] = cancelled
		if cancelled > 0 {
			changed = append(changed, "scheduled_calls")
		}
	}
	if len(changed) > 0 {
		h.afterExtensionChange(ext)
	}
	data := map[string]interface{}{"extension": ext.Extension, "changed": changed}
	if b.ClassOfService != nil {
		data["class_of_service"] = nil
		if cos != nil {
			data["class_of_service"] = cos.Key
		}
	}
	events.Publish(h.DB, ext.TenantID, events.ExtensionReset, data, events.Options{OrderKey: "extension:" + ext.Extension})
	out["changed"] = changed
	out["extension"] = h.v1ExtensionOf(ext, h.cosKeys(ext.TenantID))
	return c.JSON(out)
}
