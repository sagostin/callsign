package messaging

import (
	"time"

	"callsign/models"

	"gorm.io/gorm"
)

// connectorLogKeep is how many requests a connector's log keeps.
const connectorLogKeep = 100

// Connector log kinds.
const (
	LogSend    = "send"
	LogInbound = "inbound"
	LogStatus  = "status"
)

// LogConnectorRequest records one request for a connector's log and
// drops the oldest past the last 100. Best effort: a failure here never
// affects the message.
func LogConnectorRequest(db *gorm.DB, e models.MessagingConnectorLog, started time.Time) {
	if db == nil || e.ConnectorID == 0 {
		return
	}
	e.MS = int(time.Since(started).Milliseconds())
	if len(e.Detail) > 500 {
		e.Detail = e.Detail[:497] + "..."
	}
	if db.Create(&e).Error != nil {
		return
	}
	var cutoff models.MessagingConnectorLog
	if db.Select("id").Where("connector_id = ?", e.ConnectorID).Order("id DESC").Offset(connectorLogKeep).Limit(1).Find(&cutoff); cutoff.ID > 0 {
		db.Where("connector_id = ? AND id <= ?", e.ConnectorID, cutoff.ID).Delete(&models.MessagingConnectorLog{})
	}
}

// sendLog describes a send's outcome for the connector log.
func sendLog(item *models.MessageQueueItem, resp *SendResponse, err error) models.MessagingConnectorLog {
	e := models.MessagingConnectorLog{ConnectorID: item.ProviderID, Kind: LogSend, From: item.FromNumber, To: item.ToNumber}
	if err != nil {
		e.Detail = err.Error()
		if se, ok := err.(*SendError); ok {
			e.HTTPStatus = se.Status
		}
		return e
	}
	e.OK, e.HTTPStatus, e.ExternalID, e.Detail = true, 200, resp.MessageID, "accepted ("+resp.Status+")"
	return e
}
