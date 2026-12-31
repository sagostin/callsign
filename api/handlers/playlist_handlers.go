package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"callsign/middleware"
	"callsign/models"
	"callsign/services/audio"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
)

// The Audio page: recordings (media_db_handlers.go), music on hold (here)
// and built-in prompts (prompt_handlers.go). The same handlers serve a
// tenant, for itself, and the system admin, for everyone.

const sharedAudio = "shared_audio"

// SharedAudio marks a route group as the system admin's.
func SharedAudio(c *fiber.Ctx) error {
	c.Locals(sharedAudio, true)
	return c.Next()
}

// audioOwner is whose audio a request is about: a tenant, or 0 for what
// the system admin shares. ok is false without either.
func audioOwner(c *fiber.Ctx) (tenantID uint, ok bool) {
	if shared, _ := c.Locals(sharedAudio).(bool); shared {
		return 0, true
	}
	tenantID = middleware.GetScopedTenantID(c)
	return tenantID, tenantID != 0
}

func noTenant(c *fiber.Ctx) error {
	return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
}

func badRequest(c *fiber.Ctx, msg string) error {
	return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": msg})
}

// uploadedFile keeps a request's "file" in a temporary one until done is
// called. name is what it was called, without its extension.
func uploadedFile(c *fiber.Ctx) (path, name string, done func(), err error) {
	header, err := c.FormFile("file")
	if err != nil {
		return "", "", nil, errors.New("Choose an audio file")
	}
	tmp, err := os.CreateTemp("", "callsign-upload-*")
	if err != nil {
		return "", "", nil, err
	}
	tmp.Close()
	if err := c.SaveFile(header, tmp.Name()); err != nil {
		os.Remove(tmp.Name())
		return "", "", nil, err
	}
	base := filepath.Base(strings.ReplaceAll(header.Filename, `\`, "/"))
	return tmp.Name(), strings.TrimSuffix(base, filepath.Ext(base)), func() { os.Remove(tmp.Name()) }, nil
}

// audioError answers for a file that couldn't be converted or saved.
func (h *Handler) audioError(c *fiber.Ctx, what string, err error) error {
	if errors.Is(err, audio.ErrNoTool) {
		h.logError("MEDIA", what+": "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": err.Error()})
	}
	if audio.Shown(err) {
		return badRequest(c, err.Error())
	}
	h.logError("MEDIA", what+": "+err.Error(), h.reqFields(c, nil))
	return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The audio couldn't be saved"})
}

// ListPlaylists: GET /media/playlists: hold music, a tenant's own first and
// then what the system admin shares, with what plays when nothing else was
// chosen.
func (h *Handler) ListPlaylists(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	type playlist struct {
		models.Playlist
		Shared bool `json:"shared"`
		Plays  bool `json:"plays"` // it's what callers hear by default
	}
	layers, err := models.LoadSettingLayers(h.DB, owner, nil)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to load the default"})
	}
	scope := models.SettingScopeSystem
	if owner != 0 {
		scope = models.SettingScopeTenant
	}
	def, _ := models.LookupSetting(models.SettingsCallHandling, models.SetCHHoldMusic)
	all := []models.EffectiveSetting{layers.Resolve(def, scope)}
	h.addFileOptions(all, owner)
	set := all[0]

	plays, _ := set.Value.(string)
	if owner != 0 {
		if plays = models.HoldMusic(h.DB, owner, nil); plays == "" {
			plays = "local_stream://default"
		}
	} else if plays == models.HoldMusicAuto {
		plays = "local_stream://default"
	}
	var list []playlist
	for _, p := range models.Playlists(owner) {
		list = append(list, playlist{p, false, p.Value == plays})
	}
	if owner != 0 {
		for _, p := range models.Playlists(0) {
			if len(p.Tracks) > 0 {
				list = append(list, playlist{p, true, p.Value == plays})
			}
		}
	}
	return c.JSON(fiber.Map{"data": list, "default": fiber.Map{"own": set.Own, "inherited": set.Inherited,
		"locked": set.LockedBy != "", "options": set.Options, "plays": plays}})
}

// SetDefaultMusic: PUT /media/playlists/default: what callers on hold hear,
// or with null what's above decides.
func (h *Handler) SetDefaultMusic(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	var in struct {
		Value json.RawMessage `json:"value"`
	}
	if err := json.Unmarshal(c.Body(), &in); err != nil {
		return badRequest(c, "Invalid request payload")
	}
	scope := models.SettingScopeSystem
	set := models.SettingSet{Value: in.Value}
	if owner != 0 {
		scope = models.SettingScopeTenant
	} else {
		// Picking another one here doesn't lift a lock.
		var row models.SettingValue
		h.DB.Where("scope = ? AND scope_id = 0 AND module = ? AND key = ?", scope, models.SettingsCallHandling, models.SetCHHoldMusic).Limit(1).Find(&row)
		set.Locked = row.Locked && string(in.Value) != "null"
	}
	if err := models.SetSettingValue(h.DB, scope, owner, models.SettingsCallHandling, models.SetCHHoldMusic, set); err != nil {
		return settingError(c, err)
	}
	h.flushXMLCache()
	if fsConnected(h) {
		go func() {
			h.sofiaAPI("xml_flush_cache")
			h.reloadQueueMusic(owner)
		}()
	}
	return c.JSON(fiber.Map{"message": "Saved"})
}

// CreatePlaylist: POST /media/playlists {name}.
func (h *Handler) CreatePlaylist(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "Invalid request payload")
	}
	p, err := models.NewPlaylist(owner, in.Name)
	if err != nil {
		return badRequest(c, err.Error())
	}
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": p})
}

// playlist is the one a request names; nil means it answered.
func (h *Handler) playlist(c *fiber.Ctx) (owner uint, p *models.Playlist, resp error) {
	owner, ok := audioOwner(c)
	if !ok {
		return 0, nil, noTenant(c)
	}
	if p = models.FindPlaylist(owner, c.Params("key")); p == nil {
		return owner, nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Playlist not found"})
	}
	return owner, p, nil
}

// RenamePlaylist: PUT /media/playlists/:key {name}.
func (h *Handler) RenamePlaylist(c *fiber.Ctx) error {
	owner, p, resp := h.playlist(c)
	if p == nil {
		return resp
	}
	var in struct {
		Name string `json:"name"`
	}
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "Invalid request payload")
	}
	if err := models.RenamePlaylist(owner, p.Key, in.Name); err != nil {
		return badRequest(c, err.Error())
	}
	return c.JSON(fiber.Map{"data": models.FindPlaylist(owner, p.Key)})
}

// DeletePlaylist: DELETE /media/playlists/:key. One that a queue, a
// conference or the like plays by name stays until that's changed.
func (h *Handler) DeletePlaylist(c *fiber.Ctx) error {
	owner, p, resp := h.playlist(c)
	if p == nil {
		return resp
	}
	if owner == 0 && p.Key == models.MainPlaylist {
		return badRequest(c, "This is what plays when there's nothing else, so it can't be deleted. You can change its tracks")
	}
	if by := models.UsedBy(models.SoundUses(h.DB, p.Value)); by != "" {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("%s is played by %s. Choose other music there first", p.Name, by)})
	}
	before := models.OwnMusicStreams(owner)
	if err := models.DeletePlaylist(owner, p.Key); err != nil {
		h.logError("MEDIA", "DeletePlaylist: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The playlist couldn't be deleted"})
	}
	// Where it was the default, what's above decides again.
	b, _ := json.Marshal(p.Value)
	h.DB.Where("module = ? AND key = ? AND value = ?", models.SettingsCallHandling, models.SetCHHoldMusic, string(b)).Delete(&models.SettingValue{})
	h.musicChanged(owner, before)
	return c.JSON(fiber.Map{"message": "Playlist deleted"})
}

// AddTrack: POST /media/playlists/:key/tracks (multipart: file).
func (h *Handler) AddTrack(c *fiber.Ctx) error {
	owner, p, resp := h.playlist(c)
	if p == nil {
		return resp
	}
	src, name, done, err := uploadedFile(c)
	if err != nil {
		return badRequest(c, err.Error())
	}
	defer done()
	name, outs := p.TrackFiles(owner, name)
	before := models.OwnMusicStreams(owner)
	secs, err := audio.Convert(c.Context(), src, outs...)
	if err != nil {
		return h.audioError(c, "AddTrack", err)
	}
	h.musicChanged(owner, before)
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": models.Track{Name: name, Seconds: secs}})
}

// DeleteTrack: DELETE /media/playlists/:key/tracks?name=.
func (h *Handler) DeleteTrack(c *fiber.Ctx) error {
	owner, p, resp := h.playlist(c)
	if p == nil {
		return resp
	}
	t := p.Track(c.Query("name"))
	if t == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Track not found"})
	}
	if len(p.Tracks) == 1 {
		if owner == 0 && p.Key == models.MainPlaylist {
			return badRequest(c, "Add another track first: this playlist is what plays when there's nothing else")
		}
		if by := models.UsedBy(models.SoundUses(h.DB, p.Value)); by != "" {
			return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("This is the last track of %s, which is played by %s. Add another one first", p.Name, by)})
		}
	}
	before := models.OwnMusicStreams(owner)
	if err := t.Remove(); err != nil {
		h.logError("MEDIA", "DeleteTrack: "+err.Error(), h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "The track couldn't be deleted"})
	}
	// An emptied playlist stays in the list.
	models.KeepPlaylist(owner, p)
	h.musicChanged(owner, before)
	return c.JSON(fiber.Map{"message": "Track deleted"})
}

// StreamTrack: GET /media/playlists/:key/tracks/stream?name=&shared=1.
func (h *Handler) StreamTrack(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	if c.QueryBool("shared") {
		owner = 0
	}
	p := models.FindPlaylist(owner, c.Params("key"))
	if p == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Playlist not found"})
	}
	t := p.Track(c.Query("name"))
	if t == nil {
		return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Track not found"})
	}
	best := 0
	for r := range t.Files {
		best = max(best, r)
	}
	return sendAudio(c, t.Files[best])
}

func sendAudio(c *fiber.Ctx, path string) error {
	c.Set(fiber.HeaderContentDisposition, contentDisposition("inline", filepath.Base(path)))
	c.Set(fiber.HeaderCacheControl, "private, no-store")
	// SendFile reads the path as a URL.
	if err := c.SendFile((&url.URL{Path: path}).EscapedPath()); err != nil {
		return err
	}
	c.Set(fiber.HeaderContentType, audioContentType(path))
	return nil
}

// musicChanged makes FreeSWITCH play a tenant's music (0: the server's) as
// it now is. local_stream reads its config only at load, so a new stream is
// started (FreeSWITCH fetches its folder from local_stream.conf), an
// existing one rescans its files, and one whose last file went is stopped.
// Extensions' hold music may change too, so the directory cache is flushed.
func (h *Handler) musicChanged(owner uint, before []models.MusicStream) {
	h.flushXMLCache()
	if !fsConnected(h) {
		return
	}
	old, now := streamNames(before), streamNames(models.OwnMusicStreams(owner))
	go func() {
		h.sofiaAPI("xml_flush_cache")
		for n := range now {
			h.sofiaAPI("local_stream start " + n)
			h.sofiaAPI("local_stream reload " + n)
		}
		for n := range old {
			if !now[n] {
				h.sofiaAPI("local_stream stop " + n)
			}
		}
		h.reloadQueueMusic(owner)
	}()
}

// CompleteMusic gives music from before uploads were converted the rates it
// lacks: a call at a rate it wasn't uploaded for heard other tracks, or
// none. It runs once at startup and leaves complete tracks alone.
func (h *Handler) CompleteMusic() {
	owners := []uint{0}
	var tenants []uint
	models.Here(h.DB, "id").Model(&models.Tenant{}).Pluck("id", &tenants)
	for _, owner := range append(owners, tenants...) {
		before, made := models.OwnMusicStreams(owner), 0
		for _, p := range models.Playlists(owner) {
			for _, t := range p.Tracks {
				from, outs := p.Missing(owner, t)
				if len(outs) == 0 {
					continue
				}
				if _, err := audio.Convert(context.Background(), from, outs...); err != nil {
					log.WithFields(log.Fields{"playlist": p.Name, "track": t.Name, "tenant_id": owner}).Warnf("Hold music couldn't be converted: %v", err)
					if errors.Is(err, audio.ErrNoTool) {
						return
					}
					continue
				}
				made++
			}
		}
		if made > 0 {
			log.WithFields(log.Fields{"tenant_id": owner, "tracks": made}).Info("Hold music was completed for all call qualities")
			h.musicChanged(owner, before)
		}
	}
}

// streamNames are the names the switch knows streams with music by.
func streamNames(streams []models.MusicStream) map[string]bool {
	out := map[string]bool{}
	for _, st := range streams {
		if len(st.Dirs) == 0 {
			continue
		}
		out[st.Name] = true
		for _, r := range st.StreamRates() {
			out[fmt.Sprintf("%s/%d", st.Name, r)] = true
		}
	}
	return out
}
