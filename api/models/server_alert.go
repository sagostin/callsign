package models

import "time"

// ServerAlert is something wrong with the servers or their copies that system
// admins are told by email; see services/servers. The row stays until it has
// been over for a while.
type ServerAlert struct {
	Name  string     `gorm:"primaryKey;size:300"` // what it is about
	Text  string     `gorm:"size:2000"`
	Since time.Time  // when it was first seen
	Seen  time.Time  // when it was last seen
	Told  *time.Time // when admins were
}
