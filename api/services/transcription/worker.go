package transcription

import (
	"context"
	"errors"
	"sync/atomic"
	"time"

	"callsign/models"
	"callsign/services/speech"

	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	// maxRunning is how many jobs one API node runs at once.
	maxRunning = 4
	// keepFinished is how long finished jobs are kept: past the month whose
	// minutes they count towards.
	keepFinished = 100 * 24 * time.Hour
)

// retryAfter is the wait before each retry; a job fails after the last.
var retryAfter = []time.Duration{time.Minute, 5 * time.Minute, 30 * time.Minute}

// Worker runs transcription jobs.
type Worker struct {
	DB *gorm.DB
	// PublicURL makes the event's audio address absolute.
	PublicURL string
	Now       func() time.Time
	running   atomic.Int32
	lastPurge time.Time
}

// NewWorker makes a worker.
func NewWorker(db *gorm.DB, publicURL string) *Worker {
	return &Worker{DB: db, PublicURL: publicURL, Now: time.Now}
}

// Start runs the worker until ctx ends.
func (w *Worker) Start(ctx context.Context) {
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				w.Tick(ctx)
			}
		}
	}()
	log.Info("Transcription worker started")
}

// Tick claims due jobs and starts them, up to maxRunning at once.
func (w *Worker) Tick(ctx context.Context) {
	now := w.Now()
	// A node that died mid-job leaves it running past its claim: queue it
	// again (the attempt it used still counts).
	w.DB.Model(&models.AIJob{}).Where("state = ? AND claimed_until < ?", models.AIJobRunning, now).
		Updates(map[string]interface{}{"state": models.AIJobQueued, "claimed_until": nil, "next_run_at": now})

	free := maxRunning - int(w.running.Load())
	if free > 0 {
		var due []models.AIJob
		w.DB.Where("kind = ? AND state = ? AND (next_run_at IS NULL OR next_run_at <= ?)",
			models.AIJobTranscribe, models.AIJobQueued, now).Order("id").Limit(free).Find(&due)
		for i := range due {
			job := due[i]
			if !w.claim(&job, now) {
				continue
			}
			w.running.Add(1)
			go func() {
				defer w.running.Add(-1)
				w.Run(ctx, &job)
			}()
		}
	}
	if now.Sub(w.lastPurge) > time.Hour {
		w.lastPurge = now
		w.DB.Where("state IN ? AND finished_at < ?", []string{models.AIJobDone, models.AIJobFailed, models.AIJobSkipped},
			now.Add(-keepFinished)).Delete(&models.AIJob{})
	}
}

// claim takes a queued job for this node; false when another took it.
func (w *Worker) claim(job *models.AIJob, now time.Time) bool {
	until := now.Add(20 * time.Minute)
	res := w.DB.Model(&models.AIJob{}).Where("id = ? AND state = ? AND attempts = ?", job.ID, models.AIJobQueued, job.Attempts).
		Updates(map[string]interface{}{"state": models.AIJobRunning, "claimed_until": until, "attempts": job.Attempts + 1,
			"started_at": now})
	if res.RowsAffected != 1 {
		return false
	}
	job.State, job.Attempts, job.ClaimedUntil, job.StartedAt = models.AIJobRunning, job.Attempts+1, &until, &now
	return true
}

// Run does one claimed job and records how it went.
func (w *Worker) Run(ctx context.Context, job *models.AIJob) {
	src, err := sourceFor(w.DB, job.SourceType, job.SourceID, job.TenantID)
	if err != nil {
		w.finish(job, nil, models.AIJobSkipped, err.Error())
		return
	}
	profile, err := w.profileFor(job)
	if err != nil {
		w.retryOrFail(job, src, err.Error())
		return
	}
	audio, err := speech.FileAudio(src.audioPath())
	if src.audioPath() == "" || err != nil {
		w.finish(job, src, models.AIJobSkipped, ErrNoAudio.Error())
		return
	}
	w.DB.Model(job).Updates(map[string]interface{}{"billed_sec": float64(src.audioSecs()), "profile_id": profile.ID})
	job.BilledSec, job.ProfileID = float64(src.audioSecs()), &profile.ID
	src.setStatus(w.DB, models.AIJobRunning, "", nil)

	t, err := speech.New(profile)
	if err != nil {
		w.finish(job, src, models.AIJobFailed, err.Error())
		return
	}
	timeout := time.Duration(profile.TimeoutSec)*time.Second + 10*time.Second
	if profile.TimeoutSec <= 0 {
		timeout = 130 * time.Second
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	res, err := t.Transcribe(cctx, audio)
	cancel()

	var perr *speech.Error
	switch {
	case errors.Is(err, speech.ErrTooLarge):
		w.finish(job, src, models.AIJobFailed, err.Error())
	case errors.As(err, &perr) && perr.Permanent():
		w.finish(job, src, models.AIJobFailed, err.Error())
	case err != nil:
		w.retryOrFail(job, src, err.Error())
	case res == nil || res.Text == "":
		w.finish(job, src, models.AIJobSkipped, "No speech was heard in the message")
	default:
		src.setStatus(w.DB, models.AIJobDone, "", res)
		w.finish(job, nil, models.AIJobDone, "")
		src.published(w.DB, w.PublicURL, job, res)
	}
}

// profileFor is the job's profile, or the current default when that one
// was deleted or turned off.
func (w *Worker) profileFor(job *models.AIJob) (*models.SpeechProfile, error) {
	if job.ProfileID != nil {
		var p models.SpeechProfile
		if w.DB.Where("id = ? AND enabled = ?", *job.ProfileID, true).First(&p).Error == nil {
			return &p, nil
		}
	}
	return DefaultProfile(w.DB)
}

// retryOrFail queues the job again after a wait, or fails it after the
// last retry.
func (w *Worker) retryOrFail(job *models.AIJob, src source, msg string) {
	if job.Attempts > len(retryAfter) {
		w.finish(job, src, models.AIJobFailed, msg)
		return
	}
	next := w.Now().Add(retryAfter[job.Attempts-1])
	w.DB.Model(job).Updates(map[string]interface{}{"state": models.AIJobQueued, "claimed_until": nil,
		"next_run_at": next, "error": msg})
	if src != nil {
		// Still on its way: the portal says "queued" with the reason.
		src.setStatus(w.DB, models.AIJobQueued, msg, nil)
	}
}

// finish records a final state on the job and, when src is given, on the
// source.
func (w *Worker) finish(job *models.AIJob, src source, state, msg string) {
	now := w.Now()
	u := map[string]interface{}{"state": state, "error": msg, "claimed_until": nil, "finished_at": now}
	if state != models.AIJobDone {
		// Unbilled: the provider didn't transcribe it.
		u["billed_sec"] = 0
	}
	w.DB.Model(job).Updates(u)
	job.State, job.Error = state, msg
	if src != nil {
		src.setStatus(w.DB, state, msg, nil)
	}
	if state == models.AIJobFailed {
		log.WithFields(log.Fields{"job": job.ID, "tenant_id": job.TenantID, "source": job.SourceType}).
			Warn("Transcription failed: " + msg)
	}
}
