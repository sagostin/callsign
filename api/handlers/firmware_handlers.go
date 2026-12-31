package handlers

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
	"github.com/google/uuid"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Phone firmware. A file is uploaded in pieces, tried on one phone, then
// put in use for every phone of its models. Phones learn of it from their
// settings (models.SetPhoneURLs) and fetch the file themselves.

const maxFirmwareSize = 1 << 30

// firmwareFileTypes are the files each make's phones take.
var firmwareFileTypes = map[string]string{"yealink": ".rom", "grandstream": ".bin", "cisco": ".bin", "snom": ".bin"}

var notFileChar = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// firmwareUploads keeps pieces of one file from being written together.
var firmwareUploads sync.Mutex

func (h *Handler) firmwareDir(f *models.Firmware) string {
	base := "/usr/share/freeswitch/firmware"
	if h.Config != nil && h.Config.FirmwarePath != "" {
		base = h.Config.FirmwarePath
	}
	return filepath.Join(base, f.UUID.String())
}

func (h *Handler) firmwareFile(f *models.Firmware) string {
	return filepath.Join(h.firmwareDir(f), f.FileName)
}

func (h *Handler) loadFirmware(c *fiber.Ctx) (*models.Firmware, bool) {
	id, err := strconv.ParseUint(c.Params("id"), 10, 32)
	var f models.Firmware
	if err != nil || h.DB.First(&f, id).Error != nil {
		c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Firmware not found"})
		return nil, false
	}
	return &f, true
}

// firmwarePhone is a phone a version is for.
type firmwarePhone struct {
	ID         uint       `json:"id"`
	TenantID   uint       `json:"tenant_id"`
	Tenant     string     `json:"tenant"`
	Name       string     `json:"name"`
	MAC        string     `json:"mac"`
	Model      string     `json:"model"`
	Agent      string     `json:"agent"`      // what it said it runs, on its last settings fetch
	LastFetch  *time.Time `json:"last_fetch"` // of its settings
	State      string     `json:"state"`      // updated, waiting, not_sent, unsupported
	Trial      bool       `json:"trial"`      // chosen for this phone alone
	FirmwareID uint       `json:"firmware_id,omitempty"`
}

// phoneTemplates finds phones' templates, looking each kind up once.
func (h *Handler) phoneTemplates() func(d *models.Device) *models.DeviceTemplate {
	seen := map[string]*models.DeviceTemplate{}
	return func(d *models.Device) *models.DeviceTemplate {
		key := fmt.Sprint(d.TenantID, "|", derefOr(d.TemplateID, 0), "|", derefOr(d.ProfileID, 0), "|", strings.ToLower(d.Manufacturer), "|", strings.ToLower(d.Model))
		if t, ok := seen[key]; ok {
			return t
		}
		t := h.findDeviceTemplate(d)
		seen[key] = &t
		return &t
	}
}

// firmwarePhones lists the phones each of the versions is for, by version.
func (h *Handler) firmwarePhones(list []models.Firmware) (map[uint][]firmwarePhone, error) {
	var devices []models.Device
	if err := h.DB.Preload("Profile").Preload("Tenant").Where("enabled = ?", true).Order("tenant_id, name, id").Find(&devices).Error; err != nil {
		return nil, err
	}
	template := h.phoneTemplates()
	// Phones set up alike get the same version: look it up once.
	type alike struct {
		t       *models.DeviceTemplate
		maker   string
		model   string
		profile uint
		trial   uint
	}
	picked := map[alike]*models.Firmware{}
	choose := func(d *models.Device, t *models.DeviceTemplate, maker, model string) *models.Firmware {
		key := alike{t, maker, model, derefOr(d.ProfileID, 0), derefOr(d.FirmwareID, 0)}
		f, ok := picked[key]
		if !ok {
			f = models.ChooseFirmware(h.DB, d, t)
			picked[key] = f
		}
		return f
	}
	out := map[uint][]firmwarePhone{}
	for i := range devices {
		d := &devices[i]
		t := template(d)
		maker, model := models.PhoneModel(d, t)
		chosen := choose(d, t, maker, model)
		for j := range list {
			f := &list[j]
			if !f.Fits(maker, model) {
				continue
			}
			p := firmwarePhone{ID: d.ID, TenantID: d.TenantID, Tenant: d.Tenant.Name, Name: d.Name, MAC: d.MAC, Model: model, Agent: d.UserAgent}
			if !d.LastProvision.IsZero() {
				p.LastFetch = &d.LastProvision
			}
			mine := chosen != nil && chosen.ID == f.ID
			p.Trial = mine && d.FirmwareID != nil && *d.FirmwareID == f.ID
			switch {
			case models.AgentHasVersion(d.UserAgent, f.Version):
				p.State = "updated"
			case !t.TakesFirmware():
				p.State = "unsupported"
			case mine:
				p.State = "waiting"
			default:
				p.State = "not_sent"
			}
			out[f.ID] = append(out[f.ID], p)
		}
	}
	return out, nil
}

func (h *Handler) firmwareJSON(f *models.Firmware, phones []firmwarePhone) fiber.Map {
	counts := map[string]int{"updated": 0, "waiting": 0, "not_sent": 0, "unsupported": 0}
	for _, p := range phones {
		counts[p.State]++
	}
	missing := false
	if f.Ready() {
		_, err := os.Stat(h.firmwareFile(f))
		missing = err != nil
	}
	return fiber.Map{
		"id": f.ID, "uuid": f.UUID, "created_at": f.CreatedAt, "manufacturer": f.Manufacturer, "models": f.Models(),
		"version": f.Version, "release_notes": f.ReleaseNotes, "file_name": f.FileName, "file_size": f.FileSize,
		"received": f.Received, "checksum": f.Checksum, "ready": f.Ready(), "file_missing": missing,
		"in_use": f.IsDefault, "phones": len(phones), "counts": counts,
	}
}

// ListFirmware: GET /system/firmware
func (h *Handler) ListFirmware(c *fiber.Ctx) error {
	var list []models.Firmware
	if err := h.DB.Where("enabled = ?", true).Order("manufacturer, created_at DESC, id DESC").Find(&list).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load firmware"})
	}
	phones, err := h.firmwarePhones(list)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load phones"})
	}
	out := []fiber.Map{}
	for i := range list {
		out = append(out, h.firmwareJSON(&list[i], phones[list[i].ID]))
	}
	return c.JSON(fiber.Map{"data": out})
}

func (h *Handler) oneFirmware(c *fiber.Ctx, f *models.Firmware, status int) error {
	phones, err := h.firmwarePhones([]models.Firmware{*f})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load phones"})
	}
	list := phones[f.ID]
	if list == nil {
		list = []firmwarePhone{}
	}
	return c.Status(status).JSON(fiber.Map{"data": h.firmwareJSON(f, list), "phones": list})
}

// GetFirmware: GET /system/firmware/:id — the version and its phones.
func (h *Handler) GetFirmware(c *fiber.Ctx) error {
	f, ok := h.loadFirmware(c)
	if !ok {
		return nil
	}
	return h.oneFirmware(c, f, http.StatusOK)
}

// firmwareInput is what a version is created or changed with.
type firmwareInput struct {
	Manufacturer *string   `json:"manufacturer"`
	Models       *[]string `json:"models"`
	Version      *string   `json:"version"`
	ReleaseNotes *string   `json:"release_notes"`
	FileName     string    `json:"file_name"`
	FileSize     int64     `json:"file_size"`
}

func (in *firmwareInput) apply(f *models.Firmware) error {
	if in.Manufacturer != nil {
		f.Manufacturer = strings.TrimSpace(*in.Manufacturer)
	}
	if in.Models != nil {
		var list []string
		for _, m := range cleanList(*in.Models) {
			list = append(list, strings.TrimSpace(strings.ReplaceAll(m, ",", " ")))
		}
		f.Model = strings.Join(list, ", ")
	}
	if in.Version != nil {
		f.Version = strings.TrimSpace(*in.Version)
	}
	if in.ReleaseNotes != nil {
		f.ReleaseNotes = strings.TrimSpace(*in.ReleaseNotes)
	}
	switch {
	case firmwareFileTypes[strings.ToLower(f.Manufacturer)] == "":
		return errors.New("choose a make CallSign can update: Yealink, Grandstream, Cisco SPA or Snom")
	case len(f.Models()) == 0:
		return errors.New("add the models this version is for")
	case f.Version == "" || strings.ContainsAny(f.Version, " \t\r\n"):
		return errors.New("enter the version as the phone shows it, without spaces")
	}
	return nil
}

// CreateFirmware: POST /system/firmware — the version's details and the
// file's name and size; the file then comes in pieces.
func (h *Handler) CreateFirmware(c *fiber.Ctx) error {
	var in firmwareInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	bad := func(msg string) error {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
	}
	f := models.Firmware{Enabled: true}
	if err := in.apply(&f); err != nil {
		return bad(sentence(err))
	}
	// The name is kept: Grandstream phones ask for theirs by name.
	f.FileName = strings.Trim(notFileChar.ReplaceAllString(filepath.Base(strings.ReplaceAll(in.FileName, `\`, "/")), "_"), "._")
	want := firmwareFileTypes[strings.ToLower(f.Manufacturer)]
	if !strings.EqualFold(filepath.Ext(f.FileName), want) {
		if strings.EqualFold(filepath.Ext(f.FileName), ".zip") {
			return bad("Unzip the download first, then choose the " + want + " file inside")
		}
		return bad(f.Manufacturer + " firmware is a " + want + " file")
	}
	if len(f.FileName) > 200 {
		return bad("The file's name is too long")
	}
	if in.FileSize <= 0 || in.FileSize > maxFirmwareSize {
		return bad("The file must be between 1 byte and 1 GB")
	}
	f.FileSize = in.FileSize
	if err := h.DB.Create(&f).Error; err != nil {
		h.logError("FIRMWARE", "Create: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the firmware"})
	}
	return h.oneFirmware(c, &f, http.StatusCreated)
}

// UpdateFirmware: PUT /system/firmware/:id — its models, version or notes.
func (h *Handler) UpdateFirmware(c *fiber.Ctx) error {
	f, ok := h.loadFirmware(c)
	if !ok {
		return nil
	}
	var in firmwareInput
	if err := c.BodyParser(&in); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
	}
	in.Manufacturer = nil // the file is that make's
	if err := in.apply(f); err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": sentence(err)})
	}
	if f.IsDefault {
		if o := h.firmwareClash(f); o != nil {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Version " + o.Version + " is in use for some of those models. Stop using one of them first."})
		}
	}
	if err := h.DB.Model(f).Select("model", "version", "release_notes").Updates(f).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the firmware"})
	}
	return h.oneFirmware(c, f, http.StatusOK)
}

// firmwareClash is another version in use for some of the same phones.
func (h *Handler) firmwareClash(f *models.Firmware) *models.Firmware {
	var others []models.Firmware
	h.DB.Where("is_default = ? AND id <> ?", true, f.ID).Find(&others)
	for i := range others {
		if f.Overlaps(&others[i]) {
			return &others[i]
		}
	}
	return nil
}

// UploadFirmware: PUT /system/firmware/:id/upload?offset=n — one piece of
// the file, as the request body. The last piece makes it ready.
func (h *Handler) UploadFirmware(c *fiber.Ctx) error {
	firmwareUploads.Lock()
	defer firmwareUploads.Unlock()
	f, ok := h.loadFirmware(c)
	if !ok {
		return nil
	}
	offset, err := strconv.ParseInt(c.Query("offset"), 10, 64)
	if err != nil {
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "offset is required"})
	}
	refuse := func(msg string) error {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": msg, "received": f.Received})
	}
	n := int64(len(c.Body()))
	switch {
	case f.Ready():
		return refuse("This file has already been uploaded")
	case f.FileName == "" || f.FileSize == 0:
		return refuse("This entry was made before uploads worked. Delete it and add the version again.")
	case offset != f.Received:
		return refuse(fmt.Sprintf("Expected the piece at %d, not %d", f.Received, offset))
	case n == 0 || offset+n > f.FileSize:
		return refuse("The piece doesn't fit the file's size")
	}
	sum, err := h.writeFirmware(f, offset, c.Body())
	if err != nil {
		h.logError("FIRMWARE", "Upload: "+err.Error(), h.reqFields(c, map[string]interface{}{"firmware_id": f.ID}))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Couldn't store the file. Check the server's disk space and FIRMWARE_PATH."})
	}
	f.Received = offset + n
	f.Checksum = sum
	if sum != "" {
		f.FilePath = filepath.Join(f.UUID.String(), f.FileName)
		h.logInfo("FIRMWARE", "Uploaded "+f.Manufacturer+" "+f.Version, h.reqFields(c, map[string]interface{}{"firmware_id": f.ID, "sha256": sum}))
	}
	if err := h.DB.Model(f).Select("received", "checksum", "file_path").Updates(f).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the firmware"})
	}
	return c.JSON(fiber.Map{"data": fiber.Map{"received": f.Received, "ready": f.Ready(), "checksum": f.Checksum}})
}

// writeFirmware adds a piece; after the last it puts the file in place and
// returns its SHA-256.
func (h *Handler) writeFirmware(f *models.Firmware, offset int64, piece []byte) (sum string, err error) {
	if err := os.MkdirAll(h.firmwareDir(f), 0o755); err != nil {
		return "", err
	}
	part := h.firmwareFile(f) + ".part"
	w, err := os.OpenFile(part, os.O_RDWR|os.O_CREATE, 0o644)
	if err != nil {
		return "", err
	}
	defer w.Close()
	// A piece that failed halfway may have left bytes behind.
	if err := w.Truncate(offset); err != nil {
		return "", err
	}
	if _, err := io.Copy(io.NewOffsetWriter(w, offset), bytes.NewReader(piece)); err != nil {
		return "", err
	}
	if offset+int64(len(piece)) < f.FileSize {
		return "", w.Close()
	}
	if _, err := w.Seek(0, io.SeekStart); err != nil {
		return "", err
	}
	hash := sha256.New()
	if n, err := io.Copy(hash, w); err != nil || n != f.FileSize {
		return "", fmt.Errorf("the stored file is %d bytes, not %d (%v)", n, f.FileSize, err)
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), os.Rename(part, h.firmwareFile(f))
}

// DeleteFirmware: DELETE /system/firmware/:id — the version and its file.
func (h *Handler) DeleteFirmware(c *fiber.Ctx) error {
	f, ok := h.loadFirmware(c)
	if !ok {
		return nil
	}
	if f.IsDefault {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This version is in use. Stop using it first."})
	}
	var n, m int64
	h.DB.Model(&models.DeviceTemplate{}).Where("firmware_id = ?", f.ID).Count(&n)
	h.DB.Model(&models.DeviceProfile{}).Where("firmware_id = ?", f.ID).Count(&m)
	if n+m > 0 {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "Phone templates or profiles use this version", "template_count": n, "profile_count": m})
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.Device{}).Where("firmware_id = ?", f.ID).Update("firmware_id", nil).Error; err != nil {
			return err
		}
		return tx.Delete(f).Error
	})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete the firmware"})
	}
	if f.UUID != uuid.Nil {
		if err := os.RemoveAll(h.firmwareDir(f)); err != nil {
			h.logWarn("FIRMWARE", "Couldn't remove a deleted version's file: "+err.Error(), nil)
		}
	}
	return c.JSON(fiber.Map{"message": "Firmware deleted"})
}

func (h *Handler) firmwareSendable(f *models.Firmware) string {
	if !f.Ready() {
		return "The file hasn't finished uploading"
	}
	if _, err := os.Stat(h.firmwareFile(f)); err != nil {
		return "The file is missing on the server. Delete this version and upload it again."
	}
	return ""
}

// SetDefaultFirmware: POST /system/firmware/:id/set-default {in_use} —
// puts the version in use for every phone of its models (the default), or
// stops. Another version in use for the same models is replaced, and
// phones trying another version join the rest.
func (h *Handler) SetDefaultFirmware(c *fiber.Ctx) error {
	f, ok := h.loadFirmware(c)
	if !ok {
		return nil
	}
	in := struct {
		InUse *bool `json:"in_use"`
	}{}
	if len(c.Body()) > 0 {
		if err := c.BodyParser(&in); err != nil {
			return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid request body"})
		}
	}
	use := derefOr(in.InUse, true)
	if use {
		if why := h.firmwareSendable(f); why != "" {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": why})
		}
	}
	// Phones trying a version join the rest.
	var ending []uint
	if use {
		var trials []models.Device
		if err := h.DB.Preload("Profile").Where("firmware_id IS NOT NULL").Find(&trials).Error; err != nil {
			return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load phones"})
		}
		template := h.phoneTemplates()
		for i := range trials {
			if f.Fits(models.PhoneModel(&trials[i], template(&trials[i]))) {
				ending = append(ending, trials[i].ID)
			}
		}
	}
	err := h.DB.Transaction(func(tx *gorm.DB) error {
		if use {
			var others []models.Firmware
			if err := tx.Where("is_default = ? AND id <> ?", true, f.ID).Find(&others).Error; err != nil {
				return err
			}
			for i := range others {
				if f.Overlaps(&others[i]) {
					if err := tx.Model(&others[i]).Update("is_default", false).Error; err != nil {
						return err
					}
				}
			}
			if len(ending) > 0 {
				if err := tx.Model(&models.Device{}).Where("id IN ?", ending).Update("firmware_id", nil).Error; err != nil {
					return err
				}
			}
		}
		return tx.Model(f).Update("is_default", use).Error
	})
	if err != nil {
		h.logError("FIRMWARE", "SetDefault: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the firmware"})
	}
	return h.oneFirmware(c, f, http.StatusOK)
}

// TryFirmware: POST /system/firmware/:id/phones/:device — gives one phone
// the version and tells it, if it's signed in.
func (h *Handler) TryFirmware(c *fiber.Ctx) error {
	f, ok := h.loadFirmware(c)
	if !ok {
		return nil
	}
	if why := h.firmwareSendable(f); why != "" {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": why})
	}
	d, t, ok := h.firmwareDevice(c)
	if !ok {
		return nil
	}
	if !f.Fits(models.PhoneModel(d, t)) {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This version isn't for that phone's model"})
	}
	if !t.TakesFirmware() {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "This phone's template can't send firmware"})
	}
	if err := h.DB.Model(&models.Device{}).Where("id = ?", d.ID).Update("firmware_id", f.ID).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the phone"})
	}
	return c.JSON(fiber.Map{"message": "Saved", "told": h.resyncPhone(d)})
}

// UntryFirmware: DELETE /system/firmware/:id/phones/:device — ends the
// phone's trial. The phone keeps what it installed until it's sent another.
func (h *Handler) UntryFirmware(c *fiber.Ctx) error {
	f, ok := h.loadFirmware(c)
	if !ok {
		return nil
	}
	d, _, ok := h.firmwareDevice(c)
	if !ok {
		return nil
	}
	if err := h.DB.Model(&models.Device{}).Where("id = ? AND firmware_id = ?", d.ID, f.ID).Update("firmware_id", nil).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the phone"})
	}
	return c.JSON(fiber.Map{"message": "Saved"})
}

func (h *Handler) firmwareDevice(c *fiber.Ctx) (*models.Device, *models.DeviceTemplate, bool) {
	id, err := strconv.ParseUint(c.Params("device"), 10, 32)
	var d models.Device
	if err != nil || h.DB.Preload("Profile").First(&d, id).Error != nil {
		c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Phone not found"})
		return nil, nil, false
	}
	t := h.findDeviceTemplate(&d)
	return &d, &t, true
}

// resyncPhone asks a phone to fetch its settings now. False when it isn't
// signed in, or can't be told apart from others on its extension.
func (h *Handler) resyncPhone(d *models.Device) bool {
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return false
	}
	exact, _ := phoneRegistrations(d, h.deviceLineUsers(d), h.liveRegistrations(h.tenantDomain(d.TenantID)))
	return h.signalRegistrations(exact, false) > 0
}

// firmwareSpacing is the pause between phones told, so they don't all
// download at once.
var firmwareSpacing = 3 * time.Second

// firmwareTelling holds the versions whose phones are being told now.
var firmwareTelling sync.Map

// TellFirmwarePhones: POST /system/firmware/:id/tell — asks every phone
// waiting for the version to fetch it now, one after another. Others get
// it the next time they fetch their settings.
func (h *Handler) TellFirmwarePhones(c *fiber.Ctx) error {
	f, ok := h.loadFirmware(c)
	if !ok {
		return nil
	}
	if why := h.firmwareSendable(f); why != "" {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": why})
	}
	if h.ESLManager == nil || !h.ESLManager.IsConnected() {
		return c.Status(http.StatusServiceUnavailable).JSON(fiber.Map{"error": "The phone system isn't connected right now. Try again in a moment."})
	}
	phones, err := h.firmwarePhones([]models.Firmware{*f})
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load phones"})
	}
	var ids []uint
	for _, p := range phones[f.ID] {
		if p.State == "waiting" {
			ids = append(ids, p.ID)
		}
	}
	elsewhere := 0
	if h.Pass != nil && len(ids) > 0 { // each server tells its own tenants' phones
		var here []uint
		models.Here(h.DB, "tenant_id").Model(&models.Device{}).Where("id IN ?", ids).Pluck("id", &here)
		ids = here
		var told []*struct {
			Phones int `json:"phones"`
		}
		h.Pass.Ask(c, fiber.MethodPost, c.OriginalURL(), func(string) any {
			told = append(told, new(struct {
				Phones int `json:"phones"`
			}))
			return told[len(told)-1]
		})
		for _, t := range told {
			elsewhere += t.Phones
		}
	}
	if len(ids) == 0 {
		if elsewhere > 0 {
			return c.Status(http.StatusAccepted).JSON(fiber.Map{"message": "Telling the phones", "phones": elsewhere,
				"seconds": int(time.Duration(elsewhere-1) * firmwareSpacing / time.Second)})
		}
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "No phones are waiting for this version"})
	}
	if _, busy := firmwareTelling.LoadOrStore(f.ID, true); busy {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": "The phones are already being told"})
	}
	go func(id uint) {
		defer firmwareTelling.Delete(id)
		told := h.tellPhones(id, ids)
		log.WithFields(log.Fields{"type": "FIRMWARE", "firmware_id": id, "phones": len(ids), "told": told}).Info("Told phones to fetch their firmware")
	}(f.ID)
	return c.Status(http.StatusAccepted).JSON(fiber.Map{"message": "Telling the phones", "phones": len(ids) + elsewhere,
		"seconds": int(time.Duration(max(len(ids), elsewhere)-1) * firmwareSpacing / time.Second)})
}

// tellPhones resyncs the phones still due the version, spaced out.
func (h *Handler) tellPhones(firmwareID uint, ids []uint) (told int) {
	for i, id := range ids {
		if i > 0 {
			time.Sleep(firmwareSpacing)
		}
		var d models.Device
		if h.DB.Preload("Profile").First(&d, id).Error != nil {
			continue
		}
		// It may have been stopped or replaced since.
		t := h.findDeviceTemplate(&d)
		if f := models.ChooseFirmware(h.DB, &d, &t); f == nil || f.ID != firmwareID {
			continue
		}
		if h.resyncPhone(&d) {
			told++
		}
	}
	return told
}

// DownloadFirmware: GET /api/firmware/:uuid/* — the file, for phones. No
// sign-in: phones can't, and the random UUID isn't shown anywhere public.
// Some templates put folders before the file's name; only the name counts.
func (h *Handler) DownloadFirmware(c *fiber.Ctx) error {
	id, err := uuid.Parse(c.Params("uuid"))
	if err != nil {
		return c.SendStatus(http.StatusNotFound)
	}
	name := c.Params("*")
	name = name[strings.LastIndex(name, "/")+1:]
	var f models.Firmware
	if h.DB.Where("uuid = ? AND enabled = ?", id, true).Limit(1).Find(&f).RowsAffected == 0 || !f.Ready() || name != f.FileName {
		return c.SendStatus(http.StatusNotFound)
	}
	if err := c.SendFile(h.firmwareFile(&f)); err != nil {
		h.logError("FIRMWARE", "Couldn't send a file: "+err.Error(), map[string]interface{}{"firmware_id": f.ID})
		return c.SendStatus(http.StatusNotFound)
	}
	c.Set("Content-Type", "application/octet-stream")
	return nil
}
