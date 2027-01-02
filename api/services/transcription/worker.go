package transcription

import (
	"context"
	"errors"
	"sort"
	"strings"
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
	models.Here(w.DB, "tenant_id").Model(&models.AIJob{}).Where("state = ? AND claimed_until < ?", models.AIJobRunning, now).
		Updates(map[string]interface{}{"state": models.AIJobQueued, "claimed_until": nil, "next_run_at": now})

	free := maxRunning - int(w.running.Load())
	if free > 0 {
		var due []models.AIJob
		models.Here(w.DB, "tenant_id").Where("kind IN ? AND state = ? AND (next_run_at IS NULL OR next_run_at <= ?)",
			[]string{models.AIJobTranscribe, models.AIJobSummarize}, models.AIJobQueued, now).Order("id").Limit(free).Find(&due)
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
	if job.Kind == models.AIJobSummarize {
		w.runSummary(ctx, job)
		return
	}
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
	tracks, err := src.tracks()
	if err != nil {
		w.finish(job, src, models.AIJobSkipped, ErrNoAudio.Error())
		return
	}
	if len(tracks) == 0 {
		w.finish(job, src, models.AIJobSkipped, ErrNoSpeech.Error())
		return
	}
	billed := 0.0
	for _, t := range tracks {
		billed += t.secs
	}
	byok := profile.TenantID != nil
	if byok {
		billed = 0 // the tenant pays its provider
	}
	w.DB.Model(job).Updates(map[string]interface{}{"billed_sec": billed, "profile_id": profile.ID, "byok": byok})
	job.BilledSec, job.ProfileID, job.BYOK = billed, &profile.ID, byok
	// fail handles a failed call: on the tenant's own provider, when it
	// won't be retried and the tenant allows it, the job moves to the
	// system's.
	fail := func(msg string, permanent bool) {
		if byok && profile.FallbackToSystem && (permanent || job.Attempts > len(retryAfter)) {
			sys, err := SystemSpeechProfileFor(w.DB, job.TenantID)
			if err == nil && !overQuota(w.DB, job.TenantID, src.estimatedSecs(), w.Now()) {
				w.fallBack(job, src, sys.ID, msg)
				return
			}
		}
		if permanent {
			w.finish(job, src, models.AIJobFailed, msg)
			return
		}
		w.retryOrFail(job, src, msg)
	}
	src.setStatus(w.DB, models.AIJobRunning, "")

	t, err := speech.New(profile)
	if err != nil {
		fail(err.Error(), true)
		return
	}
	timeout := time.Duration(profile.TimeoutSec)*time.Second + 10*time.Second
	if profile.TimeoutSec <= 0 {
		timeout = 130 * time.Second
	}
	results := make([]*speech.Result, len(tracks))
	for i, tr := range tracks {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		res, err := t.Transcribe(cctx, tr.audio)
		cancel()
		var perr *speech.Error
		switch {
		case errors.Is(err, speech.ErrTooLarge), errors.As(err, &perr) && perr.Permanent():
			fail(err.Error(), true)
			return
		case err != nil:
			fail(err.Error(), false)
			return
		}
		results[i] = res
	}
	res := mergeTracks(tracks, results)
	if res == nil || res.Text == "" {
		w.finish(job, src, models.AIJobSkipped, ErrNoSpeech.Error())
		return
	}
	// Queue the summary first, so the voicemail email sees it coming.
	_, _ = EnqueueSummary(w.DB, Request{TenantID: job.TenantID, SourceType: job.SourceType, SourceID: job.SourceID,
		Trigger: models.AITriggerAutomatic})
	if err := src.saveResult(w.DB, job, profile, res); err != nil {
		w.retryOrFail(job, src, "Couldn't save the transcript: "+err.Error())
		return
	}
	w.finish(job, nil, models.AIJobDone, "")
	src.published(w.DB, w.PublicURL, job, res)
}

// mergeTracks puts the transcripts of a call's sides together, in time
// order, each segment named by its side. A single mixed track (no speaker)
// is returned as it is.
func mergeTracks(tracks []track, results []*speech.Result) *speech.Result {
	if len(results) == 1 && tracks[0].speaker == "" {
		if results[0] != nil {
			results[0].Text = strings.TrimSpace(results[0].Text)
		}
		return results[0]
	}
	out := &speech.Result{}
	for i, r := range results {
		if r == nil || strings.TrimSpace(r.Text) == "" {
			continue
		}
		if out.Language == "" {
			out.Language = r.Language
		}
		if r.DurationSec > out.DurationSec {
			out.DurationSec = r.DurationSec
		}
		segs := r.Segments
		if len(segs) == 0 {
			// No timings from the provider: the side's text as one piece.
			segs = []speech.Segment{{Start: 0, End: tracks[i].secs, Text: r.Text}}
		}
		for _, sg := range segs {
			if strings.TrimSpace(sg.Text) == "" {
				continue
			}
			sg.Text = strings.TrimSpace(sg.Text)
			sg.Speaker = tracks[i].speaker
			out.Segments = append(out.Segments, sg)
		}
	}
	sort.SliceStable(out.Segments, func(a, b int) bool { return out.Segments[a].Start < out.Segments[b].Start })
	// The text reads like a script: one line per turn, consecutive
	// segments of the same side joined.
	var lines []string
	last := ""
	for _, sg := range out.Segments {
		if sg.Speaker == last && len(lines) > 0 {
			lines[len(lines)-1] += " " + sg.Text
			continue
		}
		lines = append(lines, sg.Speaker+": "+sg.Text)
		last = sg.Speaker
	}
	out.Text = strings.Join(lines, "\n")
	return out
}

// profileFor is the job's profile, or the tenant's current one when that
// was deleted, turned off, or may no longer take the tenant's calls.
func (w *Worker) profileFor(job *models.AIJob) (*models.SpeechProfile, error) {
	if job.ProfileID != nil {
		var p models.SpeechProfile
		if w.DB.Where("id = ? AND enabled = ? AND transcribes = ?", *job.ProfileID, true, true).First(&p).Error == nil &&
			profileStillOK(w.DB, job, p.TenantID, p.OnPrem) {
			return &p, nil
		}
	}
	if job.FellBack {
		return SystemSpeechProfileFor(w.DB, job.TenantID)
	}
	return SpeechProfileFor(w.DB, job.TenantID)
}

// retryOrFail queues the job again after a wait, or fails it after the
// last retry.
func (w *Worker) retryOrFail(job *models.AIJob, src statusSetter, msg string) {
	if job.Attempts > len(retryAfter) {
		w.finish(job, src, models.AIJobFailed, msg)
		return
	}
	next := w.Now().Add(retryAfter[job.Attempts-1])
	w.DB.Model(job).Updates(map[string]interface{}{"state": models.AIJobQueued, "claimed_until": nil,
		"next_run_at": next, "error": msg})
	if src != nil {
		// Still on its way: the portal says "queued" with the reason.
		src.setStatus(w.DB, models.AIJobQueued, msg)
	}
}

// statusSetter records a job's progress on its source: the transcript's
// status, or the summary's.
type statusSetter interface {
	setStatus(db *gorm.DB, state, msg string)
}

// finish records a final state on the job and, when src is given, on the
// source.
func (w *Worker) finish(job *models.AIJob, src statusSetter, state, msg string) {
	now := w.Now()
	u := map[string]interface{}{"state": state, "error": msg, "claimed_until": nil, "finished_at": now}
	if state != models.AIJobDone {
		// Unbilled: the provider didn't transcribe it.
		u["billed_sec"] = 0
	}
	w.DB.Model(job).Updates(u)
	job.State, job.Error = state, msg
	if src != nil {
		src.setStatus(w.DB, state, msg)
	}
	if state == models.AIJobFailed {
		log.WithFields(log.Fields{"job": job.ID, "tenant_id": job.TenantID, "source": job.SourceType}).
			Warn("AI job (" + job.Kind + ") failed: " + msg)
	}
}
