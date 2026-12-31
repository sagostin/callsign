package moving

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"time"

	"callsign/models"
	"callsign/services/peer"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// Copying keeps copies of other servers' tenant files on this one, so that a
// lost server's tenants have theirs when they are moved here.
type Copying struct {
	DB   *gorm.DB
	Me   string
	Link func(server string) (*peer.Link, bool) // false when it doesn't run
	Here peer.Tenants
	Free func(path string) int64
	// Copies are those on this server's disk.
	Copies *peer.Copies
	// Mover's moves go first. Both never copy at once.
	Mover *Mover
	Every time.Duration // the pause between two rounds; a minute when it's 0

	troubled map[uint]string // by tenant: the problem already logged
}

// Keeps is the server a tenant lives on, and whether this one is to keep
// copies of its files.
func (c *Copying) Keeps(tenant uint) (home string, ok bool) {
	var homes []string
	if err := c.DB.Model(&models.Tenant{}).Where("id = ?", tenant).Pluck("server", &homes).Error; err != nil || len(homes) == 0 {
		return "", false
	}
	keepers, err := models.CopyKeepers(c.DB)
	return homes[0], err == nil && keepers[homes[0]] == c.Me
}

// Run goes round all tenants until ctx ends.
func (c *Copying) Run(ctx context.Context) {
	every := c.Every
	if every == 0 {
		every = time.Minute
	}
	for {
		if err := c.round(ctx); err != nil && ctx.Err() == nil {
			log.Warnf("Copies of other servers' files: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

func (c *Copying) round(ctx context.Context) error {
	keepers, err := models.CopyKeepers(c.DB)
	if err != nil {
		return err
	}
	var tenants []models.Tenant
	if err := c.DB.Unscoped().Select("id", "server").Order("id").Find(&tenants).Error; err != nil {
		return err
	}
	kept := map[uint]bool{}
	for _, id := range c.Copies.Kept() {
		kept[id] = true
	}
	for _, t := range tenants {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		here := kept[t.ID]
		delete(kept, t.ID)
		switch {
		case t.Server == c.Me:
			err = c.own(ctx, t.ID, here)
		case keepers[t.Server] == c.Me:
			err = c.keep(ctx, t.ID, t.Server)
		case here:
			err = c.drop(t.ID, t.Server, keepers[t.Server])
		default:
			err = nil
		}
		c.say(t.ID, err)
	}
	for id := range kept { // of tenants that were deleted
		err := c.Copies.Drop(id)
		c.say(id, err)
	}
	return nil
}

// say logs a tenant's problem once.
func (c *Copying) say(tenant uint, err error) {
	if c.troubled == nil {
		c.troubled = map[uint]string{}
	}
	switch {
	case err == nil:
		delete(c.troubled, tenant)
	case errors.Is(err, context.Canceled) || errors.Is(err, peer.ErrNotStill):
	case c.troubled[tenant] != err.Error():
		c.troubled[tenant] = err.Error()
		log.Warnf("Copies of tenant %d's files: %v", tenant, err)
	}
}

// settled is whether a tenant lives on that server and no move of it is open.
func (c *Copying) settled(tenant uint, home string) bool {
	var lives, moves int64
	return c.DB.Model(&models.Tenant{}).Where("id = ? AND server = ?", tenant, home).Count(&lives).Error == nil && lives == 1 &&
		c.DB.Model(&models.TenantMove{}).Where("tenant_id = ? AND (status IN ? OR (status = ? AND finished_at IS NULL))",
			tenant, models.MoveOpen, models.MoveCancelled).Count(&moves).Error == nil && moves == 0
}

// alone waits until no move copies, then runs f. One that wants to start
// stops f.
func (c *Copying) alone(ctx context.Context, f func(ctx context.Context) error) error {
	m := c.Mover
	select {
	case m.copies <- struct{}{}:
	case <-ctx.Done():
		return ctx.Err()
	}
	defer func() { <-m.copies }()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go func() {
		for ctx.Err() == nil {
			if m.wanting.Load() > 0 {
				stop()
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(200 * time.Millisecond):
			}
		}
	}()
	return f(ctx)
}

// keep brings the copies of a tenant's files up to date.
func (c *Copying) keep(ctx context.Context, tenant uint, home string) error {
	link, runs := c.Link(home)
	if !runs || !c.settled(tenant, home) {
		return nil
	}
	row, err := c.row(tenant, home)
	if err != nil {
		return err
	}
	var size peer.KeptSize
	err = c.alone(ctx, func(ctx context.Context) error {
		size, err = c.Copies.Keep(ctx, peer.Keeping{Link: link, Tenant: tenant, Home: home, Disks: row.Disks,
			Still: func() bool { return c.settled(tenant, home) },
			Note: func(folder, mark string) error {
				if row.Disks == nil {
					row.Disks = map[string]string{}
				}
				row.Disks[folder] = mark
				return c.set(row, map[string]any{"disks": disks(row.Disks)})
			}})
		return err
	})
	if errors.Is(err, peer.ErrNotStill) || errors.Is(err, context.Canceled) {
		return err
	}
	set := map[string]any{"files": size.Files, "bytes": size.Bytes, "problem": ""}
	if err != nil {
		set["problem"] = err.Error()
	} else {
		set["copied_at"] = time.Now()
	}
	if serr := c.set(row, set); err == nil {
		err = serr
	}
	return err
}

func disks(d map[string]string) string {
	b, _ := json.Marshal(d)
	return string(b)
}

func (c *Copying) set(row *models.TenantCopy, set map[string]any) error {
	return c.DB.Table("tenant_copies").Where("id = ?", row.ID).Updates(set).Error
}

// row is this server's line for a tenant, begun anew when that lives on
// another server than last time.
func (c *Copying) row(tenant uint, home string) (*models.TenantCopy, error) {
	row := models.TenantCopy{TenantID: tenant, Server: c.Me, From: home}
	if err := c.DB.Clauses(clause.OnConflict{DoNothing: true}).Create(&row).Error; err != nil {
		return nil, err
	}
	row = models.TenantCopy{}
	if err := c.DB.Where("tenant_id = ? AND server = ?", tenant, c.Me).First(&row).Error; err != nil {
		return nil, err
	}
	if row.From != home {
		if err := c.set(&row, map[string]any{"from_server": home, "copied_at": nil, "disks": "{}", "problem": ""}); err != nil {
			return nil, err
		}
		row.From, row.CopiedAt, row.Disks = home, nil, nil
	}
	return &row, nil
}

func (c *Copying) forgetRow(tenant uint) error {
	return c.DB.Where("tenant_id = ? AND server = ?", tenant, c.Me).Delete(&models.TenantCopy{}).Error
}

// own looks after a tenant that lives here: what were copies are its files
// now, and what a new disk hasn't got comes back from the copies elsewhere.
func (c *Copying) own(ctx context.Context, tenant uint, wereCopies bool) error {
	if !c.settled(tenant, c.Me) {
		return nil
	}
	if wereCopies {
		if err := c.Copies.Forget(tenant); err != nil {
			return err
		}
	}
	if err := c.forgetRow(tenant); err != nil {
		return err
	}
	var rows []models.TenantCopy
	if err := c.DB.Where("tenant_id = ? AND from_server = ? AND server <> ?", tenant, c.Me, c.Me).Order("copied_at DESC").Find(&rows).Error; err != nil || len(rows) == 0 {
		return err
	}
	roots, err := c.Here.Folders(tenant)
	if err != nil {
		return err
	}
	for i := range rows {
		row := &rows[i]
		lost := map[string]bool{}
		for j := range roots {
			if was, known := row.Disks[roots[j].Name]; known && was != roots[j].Disk() {
				lost[roots[j].Name] = true
			}
		}
		if len(lost) == 0 {
			continue
		}
		link, runs := c.Link(row.Server)
		if !runs {
			continue
		}
		n := 0
		c.Mover.Files(tenant, func() {
			err = c.alone(ctx, func(ctx context.Context) error {
				var err error
				n, err = (&peer.Taking{Link: link, Tenant: tenant, Tenants: c.Here, Free: c.Free, Only: lost}).Copy(ctx)
				return err
			})
		})
		if err != nil {
			return fmt.Errorf("its lost files don't come back from %s yet: %w", row.Server, err)
		}
		if n > 0 {
			log.Infof("Tenant %d: %d files came back from %s, as the disk here is another one", tenant, n, row.Server)
		}
		now := maps.Clone(row.Disks)
		for j := range roots {
			if name := roots[j].Name; lost[name] {
				if err := os.MkdirAll(roots[j].Path, 0o755); err != nil {
					return err
				}
				if now[name] = roots[j].Disk(); now[name] == "" {
					return fmt.Errorf("%s can't be written to", name)
				}
			}
		}
		if err := c.set(row, map[string]any{"disks": disks(now)}); err != nil {
			return err
		}
	}
	return nil
}

// drop deletes copies that another server keeps now, once it has them all.
func (c *Copying) drop(tenant uint, home, keeper string) error {
	if _, runs := c.Link(home); !runs || !c.settled(tenant, home) {
		return nil
	}
	if keeper != "" {
		var n int64
		if err := c.DB.Model(&models.TenantCopy{}).Where("tenant_id = ? AND server = ? AND from_server = ? AND copied_at IS NOT NULL", tenant, keeper, home).
			Count(&n).Error; err != nil || n == 0 {
			return err
		}
	}
	if err := c.Copies.Drop(tenant); err != nil {
		return err
	}
	return c.forgetRow(tenant)
}

// From is what a lost server's tenant has as copies on another one, for a move
// to this server, which has none.
func (c *Copying) From(tenant uint, lost string) (Copied, bool) {
	var rows []models.TenantCopy
	if c.DB.Where("tenant_id = ? AND from_server = ? AND server <> ?", tenant, lost, c.Me).Order("copied_at DESC").Find(&rows).Error != nil {
		return nil, false
	}
	for _, row := range rows {
		if link, runs := c.Link(row.Server); runs {
			return &peer.Taking{Link: link, Tenant: tenant, Tenants: c.Here, Free: c.Free, Copies: c.Copies, From: lost}, true
		}
	}
	return nil, false
}

// Has is whether this server has copies of a tenant's files on another one.
func (c *Copying) Has(tenant uint, lost string) bool {
	from, ok := c.Copies.Has(tenant)
	return ok && from == lost
}

// CopiesOf are the copies of a tenant's files on other servers.
func CopiesOf(db *gorm.DB, tenant uint) ([]models.TenantCopy, error) {
	rows := []models.TenantCopy{}
	return rows, db.Where("tenant_id = ?", tenant).Order("server").Find(&rows).Error
}
