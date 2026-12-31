package servers

import (
	"callsign/database"
	"context"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Database is how the database that several servers share, and its copy, are.
type Database struct {
	Hosts []DatabaseHost `json:"hosts"` // empty when only one is set
	// Copy is how the copy is, by the main one; nil when none is expected.
	Copy *Copy `json:"copy"`
}

// DatabaseHost is one of the databases in POSTGRES_HOST.
type DatabaseHost struct {
	Host  string `json:"host"`
	State string `json:"state"` // main, copy, outdated, lost, or other: no copy yet
}

// Databases reads how the databases are. It's nil without PostgreSQL. set is
// nil when this server knows only one.
func Databases(ctx context.Context, db *gorm.DB, set *database.Set) *Database {
	if db.Dialector.Name() != "postgres" {
		return nil
	}
	out := &Database{Hosts: []DatabaseHost{}}
	var is struct {
		Copy
		Expected bool
	}
	// The place kept for a copy in the log stays when the copy is away.
	if err := db.Raw(`SELECT true AS expected, COALESCE(r.state = 'streaming', false) AS connected,
		COALESCE(pg_wal_lsn_diff(pg_current_wal_lsn(), r.replay_lsn), 0)::bigint AS behind, COALESCE(s.wal_status = 'lost', false) AS broken
		FROM pg_replication_slots s LEFT JOIN pg_stat_replication r ON r.pid = s.active_pid WHERE s.slot_name = ?`, Slot).Scan(&is).Error; err != nil {
		log.Warnf("Couldn't read how the copy of the database is: %v", err)
	} else if is.Expected {
		out.Copy = &is.Copy
	}
	if set == nil {
		return out
	}
	current := set.Current()
	states := set.States(ctx)
	system := ""
	for _, s := range states {
		if s.Host == current {
			system = s.System
		}
	}
	for _, s := range states {
		h := DatabaseHost{Host: s.Host, State: "copy"}
		switch {
		case s.Err != nil:
			h.State = "lost"
		case s.Host == current && !s.Following:
			h.State = "main"
		case system != "" && s.System != system:
			h.State = "other"
		case !s.Following:
			h.State = "outdated"
		}
		out.Hosts = append(out.Hosts, h)
	}
	return out
}
