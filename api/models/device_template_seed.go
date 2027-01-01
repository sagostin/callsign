package models

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"sync"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Device templates imported from FusionPBX (MPL-1.1). See
// devicetemplates/NOTICE.md for attribution, the upstream commit and the
// variable mapping, and devicetemplates/tools/convert.py for the converter.
//
//go:embed devicetemplates/manifest.json devicetemplates/fusionpbx_defaults.json devicetemplates/converted devicetemplates/upstream devicetemplates/NOTICE.md devicetemplates/LICENSE-MPL-1.1.txt
var deviceTemplateFS embed.FS

// DeviceTemplateSource is the pristine copy of a seeded template: the
// converted CallSign template and the raw upstream file(s) it came from.
// Seeding keeps it current; nobody edits it, so it is what a template is
// diffed against.
type DeviceTemplateSource struct {
	ID        uint      `json:"id" gorm:"primaryKey"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`

	Key     string `json:"key" gorm:"column:source_key;uniqueIndex;not null"` // e.g. fusionpbx/yealink/t54w
	Version int    `json:"version"`

	Name         string `json:"name"`
	Manufacturer string `json:"manufacturer"`
	Model        string `json:"model"`
	Family       string `json:"family"`
	ConfigType   string `json:"config_type"`

	UpstreamRepo   string `json:"upstream_repo"`
	UpstreamCommit string `json:"upstream_commit"`
	UpstreamPaths  string `json:"upstream_paths"` // comma separated, relative to the upstream provision dir
	License        string `json:"license"`
	Fixups         string `json:"fixups" gorm:"type:text"` // manual fixes applied before conversion, one per line

	Converted     string `json:"-" gorm:"type:text"`
	ConvertedHash string `json:"converted_hash"`
	Raw           string `json:"-" gorm:"type:text"`
}

// deviceTemplateManifest mirrors devicetemplates/manifest.json.
type deviceTemplateManifest struct {
	UpstreamRepo   string                       `json:"upstream_repo"`
	UpstreamCommit string                       `json:"upstream_commit"`
	License        string                       `json:"license"`
	Templates      []deviceTemplateManifestItem `json:"templates"`
}

type deviceTemplateManifestItem struct {
	Key              string   `json:"key"`
	Name             string   `json:"name"`
	Description      string   `json:"description"`
	Manufacturer     string   `json:"manufacturer"`
	Model            string   `json:"model"`
	Family           string   `json:"family"`
	ConfigType       string   `json:"config_type"`
	MACPattern       string   `json:"mac_pattern"`
	Version          int      `json:"version"`
	UpstreamPaths    []string `json:"upstream_paths"`
	Converted        string   `json:"converted"`
	Header           string   `json:"header"`
	SeparatorComment string   `json:"separator_comment"`
	ConvertedSHA256  string   `json:"converted_sha256"`
	RawSHA256        string   `json:"raw_sha256"`
	Fixups           []string `json:"fixups"`
}

// SeedTemplate is one template ready to seed, with its contents loaded.
type SeedTemplate struct {
	deviceTemplateManifestItem
	ConvertedText  string
	RawText        string
	UpstreamRepo   string
	UpstreamCommit string
	License        string
}

var (
	seedTemplatesOnce sync.Once
	seedTemplates     []SeedTemplate
	seedTemplatesErr  error

	fusionDefaultsOnce sync.Once
	fusionDefaults     map[string]string
)

// SeedDeviceTemplates loads the embedded templates.
func SeedDeviceTemplates() ([]SeedTemplate, error) {
	seedTemplatesOnce.Do(func() {
		seedTemplates, seedTemplatesErr = loadSeedTemplates()
	})
	return seedTemplates, seedTemplatesErr
}

func loadSeedTemplates() ([]SeedTemplate, error) {
	const root = "devicetemplates"
	data, err := deviceTemplateFS.ReadFile(root + "/manifest.json")
	if err != nil {
		return nil, err
	}
	var m deviceTemplateManifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("device template manifest: %w", err)
	}
	out := make([]SeedTemplate, 0, len(m.Templates))
	for _, item := range m.Templates {
		conv, err := deviceTemplateFS.ReadFile(path.Join(root, item.Converted))
		if err != nil {
			return nil, err
		}
		raw, err := assembleRaw(root, item)
		if err != nil {
			return nil, err
		}
		if sha256Hex(string(conv)) != item.ConvertedSHA256 || sha256Hex(raw) != item.RawSHA256 {
			return nil, fmt.Errorf("device template %s: embedded files do not match manifest", item.Key)
		}
		out = append(out, SeedTemplate{
			deviceTemplateManifestItem: item,
			ConvertedText:              string(conv),
			RawText:                    raw,
			UpstreamRepo:               m.UpstreamRepo,
			UpstreamCommit:             m.UpstreamCommit,
			License:                    m.License,
		})
	}
	return append(out, blankGateway()), nil
}

// blankGateway is an empty settings file for the maker's big gateways:
// their settings have numbers that differ by model, so the device profile
// says what goes in.
func blankGateway() SeedTemplate {
	text := `<?xml version="1.0" encoding="UTF-8" ?>
<gs_provision version="1">
<mac>{{$.MAC}}</mac>
  <config version="1">
  </config>
</gs_provision>
`
	return SeedTemplate{
		deviceTemplateManifestItem: deviceTemplateManifestItem{
			Key: "callsign/grandstream/gateway", Name: "Grandstream gateway (blank)", Manufacturer: "Grandstream", Model: "Gateway",
			Description: "An empty settings file. What goes in it is set on the device profile, for each port.",
			ConfigType:  "xml", Version: 1, ConvertedSHA256: sha256Hex(text), RawSHA256: sha256Hex(text),
		},
		ConvertedText: text, RawText: text,
	}
}

// assembleRaw rebuilds the upstream text the converter worked on: the file
// itself, or for multi-file templates the files joined with separators
// (the same separators appear in the converted template, so diffs line up).
func assembleRaw(root string, item deviceTemplateManifestItem) (string, error) {
	var b strings.Builder
	if len(item.UpstreamPaths) > 1 && item.Header != "" {
		b.WriteString(item.Header + "\n")
	}
	for _, p := range item.UpstreamPaths {
		data, err := deviceTemplateFS.ReadFile(path.Join(root, p))
		if err != nil {
			return "", err
		}
		if len(item.UpstreamPaths) > 1 {
			label := strings.ReplaceAll(path.Base(p), "{$mac}", "{mac}")
			b.WriteString(fmt.Sprintf("%s ---- FusionPBX file: %s ----\n", item.SeparatorComment, label))
		}
		s := string(data)
		b.WriteString(s)
		if !strings.HasSuffix(s, "\n") {
			b.WriteString("\n")
		}
	}
	return b.String(), nil
}

// FusionPBXDefaultSettings returns a copy of the FusionPBX default
// provisioning settings (enabled ones, credentials excluded).
func FusionPBXDefaultSettings() map[string]string {
	fusionDefaultsOnce.Do(func() {
		fusionDefaults = map[string]string{}
		data, err := deviceTemplateFS.ReadFile("devicetemplates/fusionpbx_defaults.json")
		if err == nil {
			_ = json.Unmarshal(data, &fusionDefaults)
		}
	})
	out := make(map[string]string, len(fusionDefaults))
	for k, v := range fusionDefaults {
		out[k] = v
	}
	return out
}

// DeviceTemplateNotice returns the attribution notice for the imported templates.
func DeviceTemplateNotice() string {
	data, _ := deviceTemplateFS.ReadFile("devicetemplates/NOTICE.md")
	return string(data)
}

func sha256Hex(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

// SeedSystemDeviceTemplates creates or updates the system (tenant-less)
// device templates imported from FusionPBX. It is idempotent:
//
//   - the DeviceTemplateSource row (pristine converted + raw upstream text)
//     is always brought up to date;
//   - a missing system template is created;
//   - an existing system template is updated only when it is untouched
//     (its content still hashes to the SourceHash it was seeded with) and
//     the seed is newer; edited ones are left alone;
//   - a system template an admin deleted is not recreated;
//   - tenant templates (including clones of seeded ones) are never touched.
func SeedSystemDeviceTemplates(db *gorm.DB) error {
	items, err := SeedDeviceTemplates()
	if err != nil {
		return err
	}
	created, updated, kept := 0, 0, 0
	for _, it := range items {
		if err := upsertTemplateSource(db, it); err != nil {
			return err
		}

		var tmpl DeviceTemplate
		err := db.Unscoped().Where("source_key = ? AND tenant_id IS NULL", it.Key).First(&tmpl).Error
		switch {
		case errors.Is(err, gorm.ErrRecordNotFound):
			tmpl = DeviceTemplate{
				Name:           it.Name,
				Description:    it.Description,
				Manufacturer:   it.Manufacturer,
				Model:          it.Model,
				Family:         it.Family,
				ConfigTemplate: it.ConvertedText,
				ConfigType:     it.ConfigType,
				MACPattern:     it.MACPattern,
				IsSystem:       true,
				Enabled:        true,
				SourceKey:      it.Key,
				SourceVersion:  it.Version,
				SourceHash:     it.ConvertedSHA256,
			}
			if err := db.Create(&tmpl).Error; err != nil {
				return fmt.Errorf("seed device template %s: %w", it.Key, err)
			}
			created++
		case err != nil:
			return err
		case tmpl.DeletedAt.Valid:
			// Deleted by an admin: respect that.
		case tmpl.SourceHash == it.ConvertedSHA256:
			// Already current.
		case sha256Hex(tmpl.ConfigTemplate) != tmpl.SourceHash:
			kept++ // edited: never overwrite
		case it.Version >= tmpl.SourceVersion:
			if err := db.Model(&tmpl).Updates(map[string]interface{}{
				"config_template": it.ConvertedText,
				"config_type":     it.ConfigType,
				"source_version":  it.Version,
				"source_hash":     it.ConvertedSHA256,
			}).Error; err != nil {
				return fmt.Errorf("update device template %s: %w", it.Key, err)
			}
			updated++
		}
	}
	log.WithFields(log.Fields{"created": created, "updated": updated, "edited_kept": kept}).
		Info("Seeded FusionPBX device templates")
	return nil
}

func upsertTemplateSource(db *gorm.DB, it SeedTemplate) error {
	src := DeviceTemplateSource{
		Key:            it.Key,
		Version:        it.Version,
		Name:           it.Name,
		Manufacturer:   it.Manufacturer,
		Model:          it.Model,
		Family:         it.Family,
		ConfigType:     it.ConfigType,
		UpstreamRepo:   it.UpstreamRepo,
		UpstreamCommit: it.UpstreamCommit,
		UpstreamPaths:  strings.Join(stripUpstreamPrefix(it.UpstreamPaths), ","),
		License:        it.License,
		Fixups:         strings.Join(it.Fixups, "\n"),
		Converted:      it.ConvertedText,
		ConvertedHash:  it.ConvertedSHA256,
		Raw:            it.RawText,
	}
	var existing DeviceTemplateSource
	err := db.Where("source_key = ?", it.Key).First(&existing).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return db.Create(&src).Error
	}
	if err != nil {
		return err
	}
	if existing.ConvertedHash == src.ConvertedHash && existing.Version == src.Version &&
		existing.UpstreamCommit == src.UpstreamCommit && sha256Hex(existing.Raw) == it.RawSHA256 {
		return nil
	}
	src.ID = existing.ID
	src.CreatedAt = existing.CreatedAt
	return db.Save(&src).Error
}

func stripUpstreamPrefix(paths []string) []string {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = strings.TrimPrefix(p, "upstream/")
	}
	return out
}

// AnnotateDeviceTemplates fills the computed Modified / UpdateAvailable
// fields of templates that come from a seed.
func AnnotateDeviceTemplates(db *gorm.DB, templates []DeviceTemplate) {
	for i := range templates {
		templates[i].ProfileSettings = ProfileSettingsTaken(templates[i].Manufacturer, templates[i].ConfigTemplate)
		if phoneMaker(templates[i].Manufacturer) == "snom" {
			templates[i].ProfileZones = SnomZones()
		}
	}
	keys := []string{}
	for _, t := range templates {
		if t.SourceKey != "" {
			keys = append(keys, t.SourceKey)
		}
	}
	if len(keys) == 0 {
		return
	}
	var sources []DeviceTemplateSource
	db.Select("source_key", "version", "converted_hash").Where("source_key IN ?", keys).Find(&sources)
	byKey := map[string]DeviceTemplateSource{}
	for _, s := range sources {
		byKey[s.Key] = s
	}
	for i := range templates {
		t := &templates[i]
		src, ok := byKey[t.SourceKey]
		if !ok {
			continue
		}
		hash := sha256Hex(t.ConfigTemplate)
		t.Modified = hash != src.ConvertedHash
		t.UpdateAvailable = t.Modified && t.SourceVersion < src.Version
	}
}
