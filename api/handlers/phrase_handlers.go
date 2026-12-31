package handlers

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"callsign/models"

	"github.com/gofiber/fiber/v2"
)

// Phrases, the Audio page's second tab (models.AudioPhrase): a tenant's
// own, or under /system the ones every tenant can use.

type phraseInput struct {
	Name        string               `json:"name"`
	Description string               `json:"description"`
	Pieces      []models.PhrasePiece `json:"pieces"`
}

// ListPhrases: GET /audio-library/phrases: with the shared ones for a tenant.
func (h *Handler) ListPhrases(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	list := []models.AudioPhrase{}
	if err := h.DB.Where("tenant_id IN ?", []uint{owner, 0}).Order("name, id").Find(&list).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to fetch phrases"})
	}
	for i := range list {
		list[i].Shared = owner != 0 && list[i].TenantID == 0
	}
	return c.JSON(fiber.Map{"data": list})
}

// readPhrase puts a request on p, checked; ok false means it answered.
func (h *Handler) readPhrase(c *fiber.Ctx, p *models.AudioPhrase) (ok bool, resp error) {
	var in phraseInput
	if err := c.BodyParser(&in); err != nil {
		return false, badRequest(c, "Invalid input")
	}
	p.Name, p.Description, p.Pieces = strings.TrimSpace(in.Name), strings.TrimSpace(in.Description), in.Pieces
	if p.Name == "" {
		return false, badRequest(c, "Give the phrase a name")
	}
	if err := models.CheckPhrasePieces(h.DB, p.TenantID, p.Pieces); err != nil {
		return false, badRequest(c, err.Error())
	}
	return true, nil
}

// CreatePhrase: POST /audio-library/phrases {name, description, pieces}
func (h *Handler) CreatePhrase(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	p := models.AudioPhrase{TenantID: owner}
	if ok, resp := h.readPhrase(c, &p); !ok {
		return resp
	}
	if err := h.DB.Create(&p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the phrase"})
	}
	h.preparePhrase(&p)
	return c.Status(http.StatusCreated).JSON(fiber.Map{"data": p})
}

// ownPhrase is the phrase a request names, one of the owner's own; nil
// means it answered.
func (h *Handler) ownPhrase(c *fiber.Ctx) (*models.AudioPhrase, error) {
	owner, ok := audioOwner(c)
	if !ok {
		return nil, noTenant(c)
	}
	id, _ := strconv.Atoi(c.Params("id"))
	var p models.AudioPhrase
	if err := h.DB.Where("id = ? AND tenant_id = ?", id, owner).First(&p).Error; err != nil {
		return nil, c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "Phrase not found"})
	}
	return &p, nil
}

// UpdatePhrase: PUT /audio-library/phrases/:id
func (h *Handler) UpdatePhrase(c *fiber.Ctx) error {
	p, resp := h.ownPhrase(c)
	if p == nil {
		return resp
	}
	if ok, resp := h.readPhrase(c, p); !ok {
		return resp
	}
	if err := h.DB.Save(p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to save the phrase"})
	}
	h.preparePhrase(p)
	return c.JSON(fiber.Map{"data": p})
}

// DeletePhrase: DELETE /audio-library/phrases/:id. One that's played
// somewhere stays until that's changed.
func (h *Handler) DeletePhrase(c *fiber.Ctx) error {
	p, resp := h.ownPhrase(c)
	if p == nil {
		return resp
	}
	if by := models.UsedBy(models.SoundUses(h.DB, models.PhraseRef(p.ID))); by != "" {
		return c.Status(http.StatusConflict).JSON(fiber.Map{"error": fmt.Sprintf("%s is played by %s. Choose something else there first", p.Name, by)})
	}
	if err := h.DB.Delete(p).Error; err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete the phrase"})
	}
	return c.JSON(fiber.Map{"message": "Deleted"})
}

func (h *Handler) preparePhrase(p *models.AudioPhrase) {
	if p.TenantID != 0 { // a shared one is read in each tenant's voice
		h.speaker().Prepare(p.TenantID, models.PhraseSpokenTexts(p.Pieces))
	}
}

// sampleValues stand in for what a call fills in, by how it's read.
var sampleValues = map[string]string{
	models.SayDigits: "1234", models.SayNumber: "3", models.SaySpelled: "ab12", models.SayCurrency: "12.50",
}

// samplePieces are pieces as a call could fill them in.
func samplePieces(pieces []models.PhrasePiece) []models.PhrasePiece {
	out := append([]models.PhrasePiece{}, pieces...)
	for i, p := range out {
		switch {
		case p.Type == models.PhraseText:
			out[i].Text = models.FillPhrase(p.Text, func(name string) string { return strings.ReplaceAll(name, "_", " ") })
		case p.Type == models.PhraseValue && strings.Contains(p.Value, "${"):
			if out[i].Value = sampleValues[p.Format]; out[i].Value == "" {
				out[i].Value = "${" + models.PhraseNow + "}"
			}
		}
	}
	return out
}

// ListenToPhrase: POST /audio-library/phrases/listen {pieces}: a phrase as
// callers will hear it, with samples for what a call fills in. FreeSWITCH
// plays it to nobody, so it takes as long as it lasts.
func (h *Handler) ListenToPhrase(c *fiber.Ctx) error {
	owner, ok := audioOwner(c)
	if !ok {
		return noTenant(c)
	}
	var in phraseInput
	if err := c.BodyParser(&in); err != nil {
		return badRequest(c, "Invalid input")
	}
	if err := models.CheckPhrasePieces(h.DB, owner, in.Pieces); err != nil {
		return badRequest(c, err.Error())
	}
	if h.ESLManager == nil || !fsConnected(h) {
		return c.Status(http.StatusBadGateway).JSON(fiber.Map{"error": "The phone system isn't connected"})
	}
	pack := ""
	if owner != 0 {
		pack = models.Language(h.DB, owner, nil)
	}
	list := h.ESLManager.PreviewPhrase(owner, pack, samplePieces(in.Pieces), nil)
	if list == "" {
		return badRequest(c, "There's nothing to play")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	vars := append(models.LanguageVars(owner, pack), [2]string{"spoken_list", list})
	file, err := h.switchRecord(ctx, vars, "playback:${spoken_list}")
	if err == nil {
		defer os.Remove(file)
	}
	return sendSound(c, file, err)
}
