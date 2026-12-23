package messaging

import (
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"

	"callsign/config"
	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// A messaging connector is a MessagingProvider row: a carrier account
// (or gateway) with its credentials. System connectors have no tenant.
// Each connector has its own webhook URLs, and an adapter built from
// its row sends for it.

// AdapterFactory builds a carrier adapter from a connector's row.
type AdapterFactory func(c *models.MessagingProvider, cfg *config.Config) (SMSProvider, error)

var (
	adaptersMu sync.RWMutex
	adapters   = map[string]AdapterFactory{}
)

// RegisterAdapter makes a connector type available.
func RegisterAdapter(kind string, f AdapterFactory) {
	adaptersMu.Lock()
	adapters[kind] = f
	adaptersMu.Unlock()
}

// AdapterTypes are the connector types this server can use.
func AdapterTypes() []string {
	adaptersMu.RLock()
	defer adaptersMu.RUnlock()
	out := make([]string, 0, len(adapters))
	for k := range adapters {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func adapterFor(kind string) AdapterFactory {
	adaptersMu.RLock()
	defer adaptersMu.RUnlock()
	return adapters[kind]
}

func init() {
	RegisterAdapter(models.ProviderTelnyx, newTelnyxAdapter)
}

// newTelnyxAdapter builds a Telnyx adapter from its connector. A system
// connector with no key of its own uses the server's TELNYX_* settings,
// as installs before connectors did.
func newTelnyxAdapter(c *models.MessagingProvider, cfg *config.Config) (SMSProvider, error) {
	key := models.OpenSecret(c.APIKeyEncrypted)
	profile := c.MessagingProfileID
	if c.TenantID == nil && cfg != nil {
		if key == "" {
			key = cfg.TelnyxAPIKey
		}
		if profile == "" {
			profile = cfg.TelnyxMessagingProfile
		}
	}
	if key == "" {
		return nil, errors.New("no API key")
	}
	t := NewTelnyxProvider(key, profile)
	if c.BaseURL != "" {
		t.baseURL = strings.TrimRight(c.BaseURL, "/")
	}
	return t, nil
}

// ConnectorReady reports whether a connector can send: enabled, with a
// type this server knows and the credentials it needs.
func ConnectorReady(c *models.MessagingProvider, cfg *config.Config) error {
	if !c.Enabled {
		return errors.New("disabled")
	}
	f := adapterFor(c.Type)
	if f == nil {
		return fmt.Errorf("%s connectors aren't supported yet", c.Type)
	}
	_, err := f(c, cfg)
	return err
}

// Reload builds an adapter for every enabled connector. Call it after a
// connector changes.
func (m *Manager) Reload() {
	var rows []models.MessagingProvider
	m.DB.Where("enabled = ?", true).Find(&rows)
	out := map[uint]SMSProvider{}
	for i := range rows {
		c := &rows[i]
		f := adapterFor(c.Type)
		if f == nil {
			log.WithFields(log.Fields{"connector_id": c.ID, "type": c.Type}).Warn("Messaging connector type isn't supported")
			continue
		}
		p, err := f(c, m.Config)
		if err != nil {
			log.WithError(err).WithField("connector_id", c.ID).Warn("Messaging connector not loaded")
			continue
		}
		out[c.ID] = p
	}
	m.Queue.SetProviders(out)
	log.WithField("count", len(out)).Info("Messaging connectors loaded")
}

// GetProvider returns a connector's adapter.
func (m *Manager) GetProvider(id uint) (SMSProvider, bool) { return m.Queue.Provider(id) }

// WebhookKey is what a connector's webhooks are checked with (for
// Telnyx, the account's public key). A system Telnyx connector without
// one uses TELNYX_PUBLIC_KEY.
func (m *Manager) WebhookKey(c *models.MessagingProvider) string {
	if k := models.OpenSecret(c.WebhookSecret); k != "" {
		return k
	}
	if c.TenantID == nil && c.Type == models.ProviderTelnyx && m.Config != nil {
		return m.Config.TelnyxWebhookSecret
	}
	// Twilio-compatible carriers sign webhooks with the auth token.
	if c.Type == models.ProviderTwilioCompat {
		return models.OpenSecret(c.APISecretEncrypted)
	}
	return ""
}

// ErrConnectorNotFound: no enabled connector for a webhook URL.
var ErrConnectorNotFound = errors.New("messaging connector not found")

// ConnectorByUUID finds an enabled connector and its adapter.
func (m *Manager) ConnectorByUUID(id string) (*models.MessagingProvider, SMSProvider, error) {
	var c models.MessagingProvider
	if err := m.DB.Where("uuid = ? AND enabled = ?", id, true).First(&c).Error; err != nil {
		return nil, nil, ErrConnectorNotFound
	}
	p, ok := m.GetProvider(c.ID)
	if !ok {
		return &c, nil, nil
	}
	return &c, p, nil
}

// LegacyTelnyxConnector is the system Telnyx connector that the old
// /api/webhooks/telnyx/* URLs belong to: the default one first.
func (m *Manager) LegacyTelnyxConnector() (*models.MessagingProvider, SMSProvider) {
	var rows []models.MessagingProvider
	m.DB.Where("tenant_id IS NULL AND type = ? AND enabled = ?", models.ProviderTelnyx, true).Order("priority, id").Find(&rows)
	for i := range rows {
		if p, ok := m.GetProvider(rows[i].ID); ok {
			return &rows[i], p
		}
	}
	return nil, nil
}

// DefaultConnector is the system connector used when a number and its
// tenant have none: the enabled one with the lowest priority.
func DefaultConnector(db *gorm.DB) *models.MessagingProvider {
	var c models.MessagingProvider
	if db.Where("tenant_id IS NULL AND enabled = ?", true).Order("priority, id").First(&c).Error != nil {
		return nil
	}
	return &c
}

// ErrNotTenantNumber: a send from a number that isn't one of the
// tenant's SMS-enabled numbers.
var ErrNotTenantNumber = errors.New("not one of the tenant's SMS numbers")

// ErrNoConnector: no connector can send for the number. Such a send is
// refused rather than queued.
var ErrNoConnector = errors.New("no messaging connector can send from this number")

// SenderNumber finds the tenant's SMS-enabled number for from (in any
// stored form) and the connector that sends for it: the number's own
// connector, else the tenant's, else the system default.
func (m *Manager) SenderNumber(tenantID uint, from string) (*models.Destination, uint, error) {
	var dest models.Destination
	if err := m.DB.Where("tenant_id = ? AND destination_number IN ? AND sms_enabled = true", tenantID, NumberCandidates(from)).
		First(&dest).Error; err != nil {
		return nil, 0, fmt.Errorf("%w: %s", ErrNotTenantNumber, from)
	}
	ready := func(id uint) bool {
		var n int64
		m.DB.Model(&models.MessagingProvider{}).Where("id = ? AND enabled = ? AND (tenant_id IS NULL OR tenant_id = ?)", id, true, tenantID).Count(&n)
		_, loaded := m.GetProvider(id)
		return n > 0 && loaded
	}
	if dest.SMSProviderID != nil {
		// The number names its connector: use it or nothing, since
		// another carrier wouldn't own the number.
		if ready(*dest.SMSProviderID) {
			return &dest, *dest.SMSProviderID, nil
		}
		return &dest, 0, fmt.Errorf("%w: its connector is disabled or not set up", ErrNoConnector)
	}
	var candidates []models.MessagingProvider
	m.DB.Where("tenant_id = ? AND enabled = ?", tenantID, true).Order("priority, id").Find(&candidates)
	var system []models.MessagingProvider
	m.DB.Where("tenant_id IS NULL AND enabled = ?", true).Order("priority, id").Find(&system)
	for _, c := range append(candidates, system...) {
		if _, ok := m.GetProvider(c.ID); ok {
			return &dest, c.ID, nil
		}
	}
	return &dest, 0, ErrNoConnector
}

// CheckWebhookKey checks a webhook key's form for a connector type: a
// Telnyx public key is a base64 Ed25519 key.
func CheckWebhookKey(kind, key string) error {
	if kind == models.ProviderCallSignHTTP && len(strings.TrimSpace(key)) < 24 {
		return errors.New("Use a signing secret of at least 24 characters, or leave it empty to have one made")
	}
	if kind == models.ProviderTelnyx {
		b, err := base64.StdEncoding.DecodeString(strings.TrimSpace(key))
		if err != nil || len(b) != ed25519.PublicKeySize {
			return errors.New("The public key should be the base64 key from the carrier's portal (44 characters)")
		}
	}
	return nil
}
