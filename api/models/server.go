package models

import "time"

// Server is one CallSign server that uses this database.
type Server struct {
	Name      string     `json:"name" gorm:"primaryKey;size:255"`
	StartedAt time.Time  `json:"started_at"`
	LastSeen  time.Time  `json:"last_seen"`
	StoppedAt *time.Time `json:"stopped_at"` // stopped properly, not lost
	// Address is where the other servers reach it, when it shares the load.
	Address string `json:"address" gorm:"size:255;not null;default:''"`
	// Copies is whether it keeps copies of another one's tenant files.
	Copies bool `json:"copies" gorm:"not null;default:false"`
	// Databases is its POSTGRES_HOST: the databases it can go over to.
	Databases string `json:"databases" gorm:"size:1000;not null;default:''"`
	// SIP is where other servers send it calls (host:port), and SIPFrom where
	// its own come from. SIPProblems are the servers it can't send calls to.
	SIP         string `json:"sip" gorm:"column:sip;size:255;not null;default:''"`
	SIPFrom     string `json:"-" gorm:"column:sip_from;size:1000;not null;default:''"`
	SIPProblems string `json:"-" gorm:"column:sip_problems;size:1000;not null;default:''"`
	Run         string `json:"-" gorm:"size:64;not null;default:''"` // that run of the API
	// A standby's, as it tells the working server.
	Standby      bool       `json:"standby" gorm:"not null;default:false"`
	Note         string     `json:"note"`     // why it waits, when that needs someone
	FilesAt      *time.Time `json:"files_at"` // last complete copy of the files
	FilesProblem string     `json:"files_problem"`
}

// ServerLease is the one row that says which server works; see
// services/servers. Holder is that run of the API, not the server: a server
// started twice, or copied, must wait for itself like for any other.
type ServerLease struct {
	ID        uint   `gorm:"primaryKey;autoIncrement:false"`
	Holder    string `gorm:"size:64"`
	Server    string `gorm:"size:255"`
	Epoch     int64  // goes up each time another run takes it
	RenewedAt time.Time
	// Changes goes up when something changes that every server uses.
	Changes int64 `gorm:"not null;default:0"`
}
