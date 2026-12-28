package esl

import (
	"errors"
	"fmt"
	"strings"

	"callsign/models"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// ErrNotConnected means FreeSWITCH can't be reached right now.
var ErrNotConnected = errors.New("FreeSWITCH isn't connected")

// SetAgentStatus saves a queue agent's status in all their queues and
// applies it on the switch, which has one per agent. Both change or neither
// does: an agent who only looks paused or signed out would still be rung.
// It returns gorm.ErrRecordNotFound if the tenant has no such agent.
func SetAgentStatus(db *gorm.DB, m *Manager, tenantID uint, domain, agentName string, status models.AgentStatus) error {
	var before models.QueueAgent
	if err := db.Where("tenant_id = ? AND agent_name = ?", tenantID, agentName).
		Order("updated_at DESC").First(&before).Error; err != nil {
		return err
	}
	if m == nil || !m.IsConnected() {
		return ErrNotConnected
	}
	set := func(s models.AgentStatus) error {
		_, err := m.API(fmt.Sprintf("callcenter_config agent set status %s '%s'", agentName, s))
		return err
	}
	applied := false
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := tx.Model(&models.QueueAgent{}).Where("tenant_id = ? AND agent_name = ?", tenantID, agentName).
			Update("status", status).Error; err != nil {
			return err
		}
		// Rows whose name isn't one of the tenant's extensions are never on
		// the switch.
		if _, ok := before.LiveContact(domain); !ok {
			return nil
		}
		err := set(status)
		if err != nil && status == models.AgentStatusLoggedOut && strings.Contains(err.Error(), "Agent not found") {
			return nil // not on the switch, so not rung: as good as signed out
		}
		applied = err == nil
		return err
	})
	if err != nil && applied {
		// The switch took it, but it couldn't be saved.
		if undo := set(before.LiveStatus()); undo != nil {
			log.Errorf("callcenter: %s is %q on the switch but saved as %q: %v", agentName, status, before.LiveStatus(), undo)
		}
	}
	return err
}
