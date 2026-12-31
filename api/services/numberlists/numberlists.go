package numberlists

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"callsign/models"
	"callsign/utils/egress"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	// MaxBytes is the largest list taken.
	MaxBytes = 5 << 20
	// Every is how often lists are looked at; each has its own interval.
	Every = time.Minute
	// MinMinutes and MaxMinutes are the shortest and longest intervals.
	MinMinutes, MaxMinutes = 15, 7 * 24 * 60

	fetchTimeout = 30 * time.Second
	retryAfter   = 15 * time.Minute
	// A list that loses more than half of at least this many numbers is
	// more likely broken than right.
	shrinkFrom = 10
)

// ErrShrunk: the new list is much shorter than the one in use.
var ErrShrunk = errors.New("the list is much shorter than before")

// Apply puts a list's new numbers into use, unless it's suspiciously short
// and accept is false.
func Apply(db *gorm.DB, l *models.NumberList, entries []models.NumberListEntry, etag string, accept bool) error {
	if !accept && l.Entries >= shrinkFrom && len(entries)*2 < l.Entries {
		l.Shrunk = len(entries)
		return fmt.Errorf("%w: it went from %d numbers to %d", ErrShrunk, l.Entries, len(entries))
	}
	return l.ReplaceNumbers(db, entries, etag)
}

// Refresh fetches a list and puts it into use. When anything is wrong the
// numbers from before stay, and the list says why. changed says it has new
// numbers.
func Refresh(ctx context.Context, db *gorm.DB, l *models.NumberList, accept bool) (changed bool, err error) {
	l.Shrunk = 0
	entries, etag, same, err := fetch(ctx, l)
	if err == nil && !same {
		err = Apply(db, l, entries, etag, accept)
		changed = err == nil
	}
	now := time.Now()
	next := now.Add(time.Duration(max(l.EveryMinutes, MinMinutes)) * time.Minute)
	l.CheckedAt, l.LastError = &now, ""
	if err != nil {
		if soon := now.Add(retryAfter); soon.Before(next) {
			next = soon
		}
		l.LastError = err.Error()
	} else {
		l.LoadedAt = &now
	}
	l.NextCheckAt = &next
	if e := db.Model(&models.NumberList{}).Where("id = ? AND source_url = ?", l.ID, l.SourceURL).
		Select("checked_at", "loaded_at", "last_error", "shrunk", "next_check_at").Updates(l).Error; e != nil && err == nil {
		err = e
	}
	return changed, err
}

func fetch(ctx context.Context, l *models.NumberList) (entries []models.NumberListEntry, etag string, same bool, err error) {
	if err := egress.CheckURL(l.SourceURL); err != nil {
		return nil, "", false, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, l.SourceURL, nil)
	if err != nil {
		return nil, "", false, errors.New("the address isn't valid")
	}
	req.Header.Set("User-Agent", "CallSign")
	req.Header.Set("Accept", "application/json, text/csv, text/plain;q=0.9, */*;q=0.5")
	secret := models.OpenSecret(l.HeaderEnc)
	if l.HeaderName != "" {
		req.Header.Set(l.HeaderName, secret)
	}
	if l.ETag != "" && l.Entries > 0 {
		req.Header.Set("If-None-Match", l.ETag)
	}
	client := egress.Client(fetchTimeout)
	follow := client.CheckRedirect
	client.CheckRedirect = func(r *http.Request, via []*http.Request) error {
		// The header is for the address it was entered for.
		if l.HeaderName != "" && (r.URL.Host != req.URL.Host || r.URL.Scheme != req.URL.Scheme) {
			return errors.New("the address sends requests on to another site")
		}
		return follow(r, via)
	}
	resp, err := client.Do(req)
	if err != nil {
		var u *url.Error
		if errors.As(err, &u) { // leaves out the address, which may hold a key
			if u.Timeout() {
				return nil, "", false, errors.New("it took too long to answer")
			}
			err = u.Err
		}
		return nil, "", false, fmt.Errorf("it couldn't be fetched: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && l.ETag != "" {
		return nil, "", true, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", false, fmt.Errorf("the other side answered %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, MaxBytes+1))
	switch {
	case err != nil:
		return nil, "", false, errors.New("the answer was cut off")
	case len(body) > MaxBytes:
		return nil, "", false, fmt.Errorf("the list is larger than %d MB", MaxBytes>>20)
	}
	if entries, err = Parse(models.CountryByCode(l.Country), body); err != nil {
		return nil, "", false, err
	}
	if etag = resp.Header.Get("ETag"); len(etag) > 200 {
		etag = ""
	}
	return entries, etag, false, nil
}

// Worker refreshes the lists that are due.
type Worker struct {
	DB *gorm.DB
	// Changed is called when a list has new numbers, so rules that were
	// passed over for an empty one are used.
	Changed func()
	// Active is whether this server is the one that fetches lists. Nil: it is.
	Active func() bool
}

// Run looks after the lists until stop closes.
func (w *Worker) Run(stop <-chan struct{}) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() { <-stop; cancel() }()
	t := time.NewTicker(Every)
	defer t.Stop()
	for {
		select {
		case <-stop:
			return
		case <-t.C:
			if w.Active == nil || w.Active() {
				w.Tick(ctx)
			}
		}
	}
}

// Tick refreshes every list that's due.
func (w *Worker) Tick(ctx context.Context) {
	now := time.Now()
	var due []models.NumberList
	if err := w.DB.Where("source_url <> '' AND next_check_at <= ?", now).
		Where("tenant_id IS NULL OR tenant_id IN (?)", w.DB.Model(&models.Tenant{}).Select("id").Where("enabled = ?", true)).
		Order("next_check_at").Limit(50).Find(&due).Error; err != nil {
		log.WithError(err).Warn("Number lists: not checked")
		return
	}
	for i := range due {
		if ctx.Err() != nil {
			return
		}
		l := &due[i]
		// Taking it first keeps a second server from fetching it as well.
		if w.DB.Model(&models.NumberList{}).Where("id = ? AND next_check_at = ?", l.ID, l.NextCheckAt).
			UpdateColumn("next_check_at", now.Add(retryAfter)).RowsAffected == 0 {
			continue
		}
		if changed, err := Refresh(ctx, w.DB, l, false); err != nil {
			log.WithField("list_id", l.ID).Warnf("Number list not refreshed, the numbers from before stay in use: %v", err)
		} else if w.Changed != nil && changed {
			w.Changed()
		}
	}
}
