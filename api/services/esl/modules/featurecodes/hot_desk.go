package featurecodes

import (
	"crypto/subtle"
	"errors"
	"fmt"

	"callsign/models"

	log "github.com/sirupsen/logrus"
)

const (
	promptEnterPIN = "file_string://voicemail/vm-enter_pass.wav!digits/pound.wav" // it ends "followed by"
	promptFailAuth = "voicemail/vm-fail_auth.wav"
	hotDeskTries   = 3
)

// hotDeskPhone is the shared phone the caller dialled from: it must sign
// in with its own device credentials and have hot desking on.
func hotDeskPhone(ctx *ExecutionContext) *models.Device {
	d, err := models.HotDeskDevice(ctx.DB, ctx.TenantID, ctx.AuthUser)
	if err != nil {
		reason := "not dialled from a shared phone"
		if errors.Is(err, models.ErrHotDeskNotAllowed) {
			reason = "hot desking is off for " + d.Name
		}
		log.WithField("user", ctx.AuthUser).Info("Hot desk: " + reason)
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Hot desking not allowed", reason)
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return nil
	}
	return d
}

// handleHotDeskLogin logs an extension in on the shared phone: the
// extension's number, then its voicemail PIN.
func handleHotDeskLogin(ctx *ExecutionContext) {
	device := hotDeskPhone(ctx)
	if device == nil {
		return
	}
	// The digits after the code, or asked for when there are none.
	number := ctx.target("extension", promptEnterExt, 10)
	if number == "" && ctx.Params["extension"] != "fixed" {
		number = ctx.ask(promptEnterExt, 10)
	}
	var ext models.Extension
	if number == "" || ctx.DB.Where("tenant_id = ? AND extension = ? AND enabled = ?", ctx.TenantID, number, true).
		First(&ext).Error != nil {
		ctx.Conn.Execute("playback", promptInvalid, true)
		return
	}
	// The voicemail PIN proves who they are. Without one nobody can log in
	// as that extension.
	var box models.VoicemailBox
	if ctx.DB.Where("tenant_id = ? AND extension = ? AND enabled = ?", ctx.TenantID, number, true).
		First(&box).Error != nil || box.Password == "" {
		log.WithField("ext", number).Info("Hot desk: extension has no voicemail PIN")
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Can't log in as "+number, "it has no voicemail PIN")
		ctx.Conn.Execute("playback", promptNotAuthorized, true)
		return
	}
	ok := false
	for i := 0; i < hotDeskTries && !ctx.Conn.HungUp(); i++ {
		if pin := ctx.ask(promptEnterPIN, 10); subtle.ConstantTimeCompare([]byte(pin), []byte(box.Password)) == 1 {
			ok = true
			break
		}
		ctx.Conn.Execute("playback", promptFailAuth, true)
	}
	if !ok {
		log.WithField("ext", number).Warn("Hot desk: wrong PIN")
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepBlocked, "Wrong PIN for "+number, "")
		return
	}

	changed, err := models.HotDeskLogin(ctx.DB, device, &ext)
	if err != nil {
		log.WithError(err).Error("Hot desk: login failed")
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	applyDirectory(ctx, changed)
	who := models.ExtensionDisplayName(ctx.DB, ctx.TenantID, number)
	log.WithFields(log.Fields{"ext": number, "device": device.Name}).Info("Hot desk: logged in")
	models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepHotDesk, "Logged "+who+" in", "at "+device.Name)
	ctx.Conn.Execute("playback", promptLoggedIn, true)
}

// handleHotDeskLogout logs whoever is logged in off the shared phone.
func handleHotDeskLogout(ctx *ExecutionContext) {
	device := hotDeskPhone(ctx)
	if device == nil {
		return
	}
	ext, changed, err := models.HotDeskLogout(ctx.DB, device)
	if err != nil {
		log.WithError(err).Error("Hot desk: logout failed")
		ctx.Conn.Execute("playback", promptCannotComplete, true)
		return
	}
	if ext != "" {
		applyDirectory(ctx, changed)
		who := models.ExtensionDisplayName(ctx.DB, ctx.TenantID, ext)
		log.WithFields(log.Fields{"ext": ext, "device": device.Name}).Info("Hot desk: logged out")
		models.LogCallStep(ctx.DB, ctx.TenantID, ctx.UUID, models.StepHotDesk, "Logged "+who+" out", "at "+device.Name)
	}
	ctx.Conn.Execute("playback", promptLoggedOut, true)
}

// applyDirectory drops cached directory entries, the API's and
// FreeSWITCH's, so the new line rings at once.
func applyDirectory(ctx *ExecutionContext, users []string) {
	if models.FlushDirectory != nil {
		models.FlushDirectory(ctx.Domain, users)
	}
	if m := ctx.Service.Manager(); m != nil {
		for _, u := range users {
			if u != "" {
				m.API(fmt.Sprintf("xml_flush_cache id %s %s", u, ctx.Domain))
			}
		}
	}
}
