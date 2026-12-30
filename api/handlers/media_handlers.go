package handlers

import (
	"callsign/middleware"
	"callsign/models"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// =====================
// System Media (Sounds & Music)
// =====================

type FileNode struct {
	Name       string      `json:"name"`
	Path       string      `json:"path"` // Relative to root
	Type       string      `json:"type"` // "directory" or "file"
	Size       int64       `json:"size,omitempty"`
	Children   []*FileNode `json:"children,omitempty"`
	Source     string      `json:"source,omitempty"`      // "system" or "tenant"
	IsOverride bool        `json:"is_override,omitempty"` // true if tenant file overrides system file
}

func buildFileTree(root, currentPath string) (*FileNode, error) {
	info, err := os.Stat(currentPath)
	if err != nil {
		return nil, err
	}

	relPath := strings.TrimPrefix(currentPath, root)
	relPath = strings.TrimPrefix(relPath, "/")

	node := &FileNode{
		Name: info.Name(),
		Path: relPath,
		Type: "file",
		Size: info.Size(),
	}

	if info.IsDir() {
		node.Type = "directory"
		entries, err := os.ReadDir(currentPath)
		if err != nil {
			return nil, err
		}

		for _, entry := range entries {
			// Skip hidden files
			if strings.HasPrefix(entry.Name(), ".") {
				continue
			}

			childPath := filepath.Join(currentPath, entry.Name())
			child, err := buildFileTree(root, childPath)
			if err != nil {
				continue
			}
			node.Children = append(node.Children, child)
		}
	} else {
		// Only include audio files
		ext := strings.ToLower(filepath.Ext(node.Name))
		if ext != ".wav" && ext != ".mp3" && ext != ".ogg" {
			return nil, fmt.Errorf("skipped non-audio file")
		}
	}

	return node, nil
}

// ListTenantSounds merges system sounds with tenant overrides
func (h *Handler) ListTenantSounds(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		h.logWarn("MEDIA", "ListTenantSounds: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	systemRoot := "/usr/share/freeswitch/sounds"
	tenantRoot := fmt.Sprintf("/usr/share/freeswitch/sounds/tenants/%d", tenantID)

	// systemTree will be the base
	systemTree, err := buildFileTree(systemRoot, systemRoot)
	if err != nil {
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to scan system sounds: " + err.Error()})
	}
	markSource(systemTree, "system")

	// Tenant tree (may not exist yet)
	tenantTree, err := buildFileTree(tenantRoot, tenantRoot)
	if err == nil && tenantTree != nil {
		markSource(tenantTree, "tenant")
		mergeTrees(systemTree, tenantTree)
	}

	// Music has its own list, and the rest isn't sounds to pick.
	var filteredChildren []*FileNode
	for _, child := range systemTree.Children {
		switch child.Name {
		case "music", "tenants", "shared", "replaced", "tts_cache", "greetings":
		default:
			filteredChildren = append(filteredChildren, child)
		}
	}
	systemTree.Children = filteredChildren

	return c.JSON(fiber.Map{"data": systemTree.Children})
}

// Helper to recursively mark source on all nodes
func markSource(node *FileNode, source string) {
	node.Source = source
	for _, child := range node.Children {
		markSource(child, source)
	}
}

// mergeTrees overlays tenantNode onto systemNode
func mergeTrees(systemNode, tenantNode *FileNode) {
	// If matching file, tenant overrides system
	if systemNode.Type == "file" && tenantNode.Type == "file" {
		systemNode.Size = tenantNode.Size
		systemNode.Source = "tenant"
		systemNode.IsOverride = true
		return
	}

	// If directory, merge children
	if systemNode.Type == "directory" && tenantNode.Type == "directory" {
		// Map system children by name for quick lookup
		sysChildren := make(map[string]*FileNode)
		for _, child := range systemNode.Children {
			sysChildren[child.Name] = child
		}

		for _, tChild := range tenantNode.Children {
			if sChild, exists := sysChildren[tChild.Name]; exists {
				// Recursively merge
				mergeTrees(sChild, tChild)
			} else {
				// New tenant file/dir (shadowing nothing, just adding)
				systemNode.Children = append(systemNode.Children, tChild)
			}
		}

		// Sort children by name for consistent display
		sort.Slice(systemNode.Children, func(i, j int) bool {
			return systemNode.Children[i].Name < systemNode.Children[j].Name
		})
	}
}

// DeleteTenantSound removes a tenant sound/override
func (h *Handler) DeleteTenantSound(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		h.logWarn("MEDIA", "DeleteTenantSound: Tenant context required", h.reqFields(c, nil))
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}

	// Full logical path relative to sounds root, e.g. "en/us/callie/ivr/welcome.wav"
	targetPath := c.Query("path")
	if targetPath == "" {
		h.logWarn("MEDIA", "DeleteTenantSound: Path required", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Path required"})
	}

	if strings.Contains(targetPath, "..") {
		h.logWarn("MEDIA", "DeleteTenantSound: Invalid path", h.reqFields(c, nil))
		return c.Status(http.StatusBadRequest).JSON(fiber.Map{"error": "Invalid path"})
	}

	baseDir := fmt.Sprintf("/usr/share/freeswitch/sounds/tenants/%d", tenantID)
	fullPath := filepath.Join(baseDir, targetPath)

	if err := os.Remove(fullPath); err != nil {
		if os.IsNotExist(err) {
			h.logWarn("MEDIA", "DeleteTenantSound: File not found", h.reqFields(c, nil))
			return c.Status(http.StatusNotFound).JSON(fiber.Map{"error": "File not found"})
		}
		h.logError("MEDIA", "DeleteTenantSound: Failed to delete file", h.reqFields(c, nil))
		return c.Status(http.StatusInternalServerError).JSON(fiber.Map{"error": "Failed to delete file"})
	}

	return c.JSON(fiber.Map{"message": "File deleted, revert to system sound if applicable"})
}

// ListHoldMusicChoices lists what a tenant's queues, conferences and
// extensions can hold callers to: silence, the server's music, and the
// tenant's own uploads. "" (the default) is the tenant's music when it has
// some, else the server's; default_label says which.
func (h *Handler) ListHoldMusicChoices(c *fiber.Ctx) error {
	tenantID := middleware.GetScopedTenantID(c)
	if tenantID == 0 {
		return c.Status(http.StatusUnauthorized).JSON(fiber.Map{"error": "Tenant context required"})
	}
	type choice struct {
		Value string `json:"value"`
		Label string `json:"label"`
	}
	choices := []choice{{Value: "silence_stream://-1", Label: "Silence"}}
	for _, st := range models.SystemMusicStreams() {
		choices = append(choices, choice{Value: st.Value, Label: st.Label})
	}
	own := models.TenantMusicStreams(tenantID)
	for _, st := range own {
		choices = append(choices, choice{Value: st.Value, Label: st.Label})
	}
	// What one with no music of its own plays.
	def, plays := "Server music", models.HoldMusic(h.DB, tenantID, nil)
	for _, ch := range choices {
		if ch.Value == plays {
			def = ch.Label
		}
	}
	return c.JSON(fiber.Map{"data": choices, "default_label": def})
}
