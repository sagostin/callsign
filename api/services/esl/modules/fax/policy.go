package fax

import (
	"time"

	"callsign/services/fax/policy"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// learn tells the negotiation policy how a fax call went: the pair of
// numbers (for probing) and the remote number (for learned rules).
func (s *Service) learn(db *gorm.DB, logger *log.Entry, tenantID uint, src, dst, remote string, res faxResult) {
	o := policy.Outcome{
		Success:      res.Success,
		Negotiations: res.Negotiations,
		BadRows:      res.BadRows,
		T38Status:    res.T38Status,
		UsedT38:      usedT38(res.T38Status),
		Transferred:  res.TransferredPages,
	}
	policy.RecordPair(db, tenantID, src, dst, policy.Softmodem, o)
	if what := policy.Learn(db, tenantID, remote, o, time.Now()); what != "" {
		logger.WithFields(log.Fields{"number": policy.Normalize(db, tenantID, remote), "policy": what}).Info("Fax: negotiation policy updated")
	}
}
