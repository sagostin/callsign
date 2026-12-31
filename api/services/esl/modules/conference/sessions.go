package conference

import (
	"callsign/models"
	"callsign/services/esl"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// A session is one meeting: from the first person joining a room to the
// last one leaving. Each call stores its own join and leave, so what the
// database has doesn't depend on seeing the switch's events; sweep closes
// what a restart of the API left open.

const (
	sweepEvery = time.Minute
	// joinGrace is how long someone who has been stored may take to show up
	// in the room.
	joinGrace = 30 * time.Second
	// fileGrace lets the switch finish writing a recording.
	fileGrace = 2 * time.Second
	stopGrace = 300 * time.Millisecond
)

var (
	ErrNotInUse         = errors.New("nobody is in this conference")
	ErrAlreadyRecording = errors.New("this conference is already being recorded")
)

// join stores that p is joining conf, in its open session or a new one.
func (s *Service) join(conf *models.Conference, room string, p *models.ConferenceParticipant) (*models.ConferenceSession, error) {
	var session models.ConferenceSession
	err := s.db.Transaction(func(tx *gorm.DB) error {
		// One at a time per room, so two people can't open two sessions.
		var lock models.Conference
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&lock, conf.ID).Error; err != nil {
			return err
		}
		now := time.Now()
		if err := tx.Where("conference_id = ? AND end_time IS NULL", conf.ID).Order("id DESC").Limit(1).Find(&session).Error; err != nil {
			return err
		}
		if session.ID == 0 {
			session = models.ConferenceSession{ConferenceID: conf.ID, ConferenceName: room, TenantID: conf.TenantID, StartTime: now}
			if err := tx.Create(&session).Error; err != nil {
				return err
			}
		}
		p.SessionID, p.TenantID, p.JoinTime = session.ID, conf.TenantID, now
		if err := tx.Create(p).Error; err != nil {
			return err
		}
		in, err := stillIn(tx, session.ID)
		if err != nil {
			return err
		}
		session.MemberCount, session.MaxMembers, session.TotalJoins = in, max(session.MaxMembers, in), session.TotalJoins+1
		return tx.Model(&session).Select("member_count", "max_members", "total_joins").Updates(&session).Error
	})
	if err != nil {
		return nil, err
	}
	return &session, nil
}

func stillIn(tx *gorm.DB, sessionID uint) (int, error) {
	var n int64
	err := tx.Model(&models.ConferenceParticipant{}).Where("session_id = ? AND leave_time IS NULL", sessionID).Count(&n).Error
	return int(n), err
}

// leave stores that the call left, and ends the session after the last one.
func (s *Service) leave(session *models.ConferenceSession, uuid string) {
	now := time.Now()
	ended := false
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var lock models.Conference
		if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).Select("id").First(&lock, session.ConferenceID).Error; err != nil {
			return err
		}
		if err := tx.Model(&models.ConferenceParticipant{}).
			Where("session_id = ? AND uuid = ? AND leave_time IS NULL", session.ID, uuid).
			Update("leave_time", now).Error; err != nil {
			return err
		}
		in, err := stillIn(tx, session.ID)
		if err != nil {
			return err
		}
		up := map[string]interface{}{"member_count": in}
		if in == 0 {
			ended = true
			up["end_time"] = now
		}
		return tx.Model(&models.ConferenceSession{}).Where("id = ? AND end_time IS NULL", session.ID).Updates(up).Error
	})
	if err != nil {
		log.WithError(err).WithField("session", session.ID).Error("Conference: could not store who left")
		return
	}
	if ended {
		// The switch stops recording an empty room by itself.
		time.AfterFunc(fileGrace, func() { s.finishRecordings(session.UUID.String(), now) })
	}
}

func (s *Service) sweepLoop() {
	for range time.Tick(sweepEvery) {
		s.sweep(time.Now())
	}
}

// sweep closes sessions whose people aren't on the switch any more, because
// the API restarted while they were in a room.
func (s *Service) sweep(now time.Time) {
	var open []models.ConferenceSession
	if models.Here(s.db, "tenant_id").Where("end_time IS NULL").Find(&open).Error != nil || len(open) == 0 {
		return
	}
	rooms, err := s.ListLive()
	if err != nil {
		return // can't tell
	}
	here := map[string]bool{}
	for _, r := range rooms {
		for _, m := range r.Members {
			here[m.UUID] = true
		}
	}
	for i := range open {
		var people []models.ConferenceParticipant
		s.db.Where("session_id = ? AND leave_time IS NULL", open[i].ID).Find(&people)
		for _, p := range people {
			if !here[p.UUID] && now.Sub(p.JoinTime) > joinGrace {
				s.leave(&open[i], p.UUID)
			}
		}
		if len(people) == 0 && now.Sub(open[i].StartTime) > joinGrace {
			s.leave(&open[i], "")
		}
	}
}

// ---------- Recording ----------

// recordOnceIn starts the room's automatic recording when the call is in it.
func (s *Service) recordOnceIn(room, uuid string, left <-chan struct{}) {
	for i := 0; i < 50; i++ {
		select {
		case <-left:
			return
		case <-time.After(200 * time.Millisecond):
		}
		info, err := s.GetLiveConference(room)
		if err != nil {
			continue
		}
		for _, m := range info.Members {
			if m.UUID != uuid {
				continue
			}
			if err := s.startRecording(room, models.RecordingAutomatic); err != nil && !errors.Is(err, ErrAlreadyRecording) && !errors.Is(err, esl.ErrRecordingOff) {
				log.WithError(err).WithField("conference", room).Error("Conference: could not start recording")
			}
			return
		}
	}
}

// StartRecording records the room, for someone who asked for it.
func (s *Service) StartRecording(room string) error {
	if err := s.startRecording(room, models.RecordingOnDemand); err != nil {
		return err
	}
	s.announceRecording(room, esl.RecordingStartedPrompt)
	return nil
}

// announceRecording tells everyone in the room, when the tenant wants that.
func (s *Service) announceRecording(room, prompt string) {
	var session models.ConferenceSession
	if s.db.Where("conference_name = ?", room).Order("id DESC").First(&session).Error != nil ||
		!models.AnnounceRecordings(s.db, session.TenantID) {
		return
	}
	file := models.PromptFile(session.TenantID, models.ExtensionLanguage(s.db, session.TenantID, ""), prompt)
	if _, err := s.command(room, "play "+file); err != nil {
		log.WithError(err).WithField("conference", room).Warn("Conference: could not announce the recording")
	}
}

func (s *Service) startRecording(room, trigger string) error {
	var session models.ConferenceSession
	if s.db.Where("conference_name = ? AND end_time IS NULL", room).Order("id DESC").First(&session).Error != nil {
		return ErrNotInUse
	}
	if !models.ModuleEnabled(s.db, session.TenantID, models.ModuleRecording) {
		return esl.ErrRecordingOff
	}
	if models.RecordingStorageFull(s.db, session.TenantID) {
		return esl.ErrRecordingFull
	}
	var rec models.CallRecording
	err := s.db.Transaction(func(tx *gorm.DB) error {
		var conf models.Conference
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&conf, session.ConferenceID).Error; err != nil {
			return err
		}
		var tenant models.Tenant
		if err := tx.Select("id", "domain").First(&tenant, session.TenantID).Error; err != nil {
			return err
		}
		q := tx.Model(&models.CallRecording{}).Where("tenant_id = ? AND leg_uuid = ?", session.TenantID, session.UUID.String())
		if trigger != models.RecordingAutomatic {
			// Automatic is once a session: one that was stopped stays so.
			q = q.Where("in_progress = ?", true)
		}
		var n int64
		if err := q.Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			return ErrAlreadyRecording
		}
		now := time.Now()
		rec = models.CallRecording{
			TenantID: session.TenantID, ConferenceID: &conf.ID, CallUUID: session.UUID.String(), LegUUID: session.UUID.String(),
			Trigger: trigger, InProgress: true, Direction: "local", StartTime: now,
			CallerName: "Conference", CalleeNumber: conf.Extension, CalleeName: conf.Name,
			FilePath:   models.CallRecordingPath(tenant.Domain, fmt.Sprintf("conference_%s_%d", session.UUID, now.UnixMilli()), now),
			FileFormat: "wav", SampleRate: 16000, Channels: 1, StorageType: "local",
			RetentionDays: models.RecordingRetentionDays(tx, session.TenantID),
		}
		rec.FileName, rec.ExpiresAt = filepath.Base(rec.FilePath), now.AddDate(0, 0, rec.RetentionDays)
		// Stored first: a recording nobody could find must never be running.
		if err := tx.Create(&rec).Error; err != nil {
			return err
		}
		return tx.Model(&session).Updates(map[string]interface{}{"recording": true, "recording_path": rec.FilePath}).Error
	})
	if err != nil {
		return err
	}
	if _, err := s.command(room, "recording start "+rec.FilePath); err != nil {
		s.db.Unscoped().Delete(&rec)
		return err
	}
	log.WithFields(log.Fields{"conference": room, "trigger": trigger}).Info("Conference: recording started")
	return nil
}

// StopRecording ends the room's recording.
func (s *Service) StopRecording(room string) error {
	if _, err := s.command(room, "recording stop all"); err != nil {
		return err
	}
	var session models.ConferenceSession
	if s.db.Where("conference_name = ? AND end_time IS NULL", room).Order("id DESC").First(&session).Error == nil {
		time.Sleep(stopGrace)
		s.finishRecordings(session.UUID.String(), time.Now())
	}
	s.announceRecording(room, esl.RecordingStoppedPrompt)
	return nil
}

// finishRecordings closes the session's recordings. Give the switch time to
// write the file first.
func (s *Service) finishRecordings(session string, at time.Time) {
	var paths []string
	s.db.Model(&models.CallRecording{}).Where("leg_uuid = ? AND in_progress = ?", session, true).Pluck("file_path", &paths)
	for _, path := range paths {
		esl.FinishRecording(s.db, session, path, at)
	}
}
