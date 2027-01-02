package models

import (
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gorm.io/gorm"
)

// QueueSurvey asks a queue's callers a few questions once their agent has hung
// up. They answer each with a key from 1 to 5.
type QueueSurvey struct {
	SurveyOn        bool             `json:"survey_on" gorm:"not null;default:false"`
	SurveyQuestions []SurveyQuestion `json:"survey_questions" gorm:"serializer:json"`
	// SurveyDays is how long someone isn't asked again, by any queue.
	SurveyDays int `json:"survey_days" gorm:"not null;default:30"`
}

// SurveyQuestion is one of them. Name is what reports call it.
type SurveyQuestion struct {
	Name string `json:"name"`
	Text string `json:"text"` // spoken in the tenant's voice
	// Sound is played instead of the text: a recording, a phrase, …
	Sound string `json:"sound"`
}

// Limits of a survey, and the highest answer.
const (
	MaxSurveyQuestions = 3
	maxSurveyName      = 40
	maxSurveyText      = 300
	MaxSurveyDays      = 365
	SurveyTop          = 5
)

// CheckSurvey checks a survey's settings. Sounds are checked when they
// changed: before is what was saved.
func (s *QueueSurvey) CheckSurvey(db *gorm.DB, tenantID uint, before QueueSurvey) error {
	if s.SurveyDays < 1 || s.SurveyDays > MaxSurveyDays {
		return fmt.Errorf("survey_days must be 1 to %d", MaxSurveyDays)
	}
	if len(s.SurveyQuestions) > MaxSurveyQuestions {
		return fmt.Errorf("a survey can have up to %d questions", MaxSurveyQuestions)
	}
	if s.SurveyOn && len(s.SurveyQuestions) == 0 {
		return errors.New("add a question to the survey, or turn it off")
	}
	known := map[string]bool{"": true}
	for _, q := range before.SurveyQuestions {
		known[q.Sound] = true
	}
	seen := map[string]bool{}
	for i := range s.SurveyQuestions {
		q := &s.SurveyQuestions[i]
		q.Name, q.Text, q.Sound = strings.Join(strings.Fields(q.Name), " "), strings.TrimSpace(q.Text), strings.TrimSpace(q.Sound)
		switch {
		case q.Name == "" || utf8.RuneCountInString(q.Name) > maxSurveyName:
			return fmt.Errorf("give survey question %d a name, up to %d characters", i+1, maxSurveyName)
		case seen[strings.ToLower(q.Name)]:
			return fmt.Errorf("two survey questions are called %q", q.Name)
		case q.Text == "" && q.Sound == "":
			return fmt.Errorf("enter what callers hear for %q", q.Name)
		case utf8.RuneCountInString(q.Text) > maxSurveyText:
			return fmt.Errorf("%q is too long: use up to %d characters", q.Name, maxSurveyText)
		}
		seen[strings.ToLower(q.Name)] = true
		if !known[q.Sound] {
			if err := ValidateIVRAudio(db, tenantID, q.Sound); err != nil {
				return fmt.Errorf("sound of %q: %w", q.Name, err)
			}
		}
	}
	return nil
}

// CallSurvey is a caller who was asked, with what they answered so far.
type CallSurvey struct {
	ID       uint      `json:"id" gorm:"primaryKey"`
	TenantID uint      `json:"tenant_id" gorm:"not null;index:idx_call_surveys_tenant_asked,priority:1"`
	QueueID  uint      `json:"queue_id" gorm:"not null;index"`
	CallUUID string    `json:"call_id" gorm:"size:64;index"`
	Agent    string    `json:"agent" gorm:"size:64"` // the extension they spoke to
	Caller   string    `json:"-" gorm:"size:64;index"`
	AskedAt  time.Time `json:"asked_at" gorm:"index:idx_call_surveys_tenant_asked,priority:2"`
	// Answers are in the order they were given. Questions keep the name they
	// had then.
	Answers []SurveyAnswer `json:"answers" gorm:"serializer:json"`
}

// SurveyAnswer is one answer, 1 to SurveyTop.
type SurveyAnswer struct {
	Question string `json:"question"`
	Score    int    `json:"score"`
}

// StartSurvey records that a caller is being asked. It returns nil when they
// were asked lately, or can't be told from others. caller is their extension
// or their number in international format.
func StartSurvey(db *gorm.DB, q *Queue, call, caller, agent string, now time.Time) (*CallSurvey, error) {
	if !q.SurveyOn || len(q.SurveyQuestions) == 0 || caller == "" {
		return nil, nil
	}
	s := &CallSurvey{TenantID: q.TenantID, QueueID: q.ID, CallUUID: call, Agent: agent, Caller: caller, AskedAt: now, Answers: []SurveyAnswer{}}
	err := db.Transaction(func(tx *gorm.DB) error {
		var n int64
		if err := tx.Model(&CallSurvey{}).Where("tenant_id = ? AND caller = ? AND asked_at > ?", q.TenantID, caller, now.AddDate(0, 0, -q.SurveyDays)).
			Count(&n).Error; err != nil {
			return err
		}
		if n > 0 {
			s = nil
			return nil
		}
		return tx.Create(s).Error
	})
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Answer stores one more answer.
func (s *CallSurvey) Answer(db *gorm.DB, question string, score int) error {
	s.Answers = append(s.Answers, SurveyAnswer{Question: question, Score: score})
	return db.Model(s).Select("answers").Updates(s).Error
}

// SurveysOf are the answers given on these calls, by call.
func SurveysOf(db *gorm.DB, tenantID uint, calls []string) (map[string][]SurveyAnswer, error) {
	out := map[string][]SurveyAnswer{}
	if len(calls) == 0 {
		return out, nil
	}
	var rows []CallSurvey
	err := db.Where("tenant_id = ? AND call_uuid IN ?", tenantID, calls).Order("id").Find(&rows).Error
	for _, r := range rows {
		if len(r.Answers) > 0 {
			out[r.CallUUID] = append(out[r.CallUUID], r.Answers...)
		}
	}
	return out, err
}

// SurveyScore is the average of some answers.
type SurveyScore struct {
	Name    string  `json:"name"`
	Answers int     `json:"answers"`
	Average float64 `json:"average"`
	sum     int
}

func (s *SurveyScore) add(score int) {
	s.Answers++
	s.sum += score
	s.Average = math.Round(float64(s.sum)*10/float64(s.Answers)) / 10
}

// SurveyReport is what came of the surveys of a range.
type SurveyReport struct {
	Asked     int           `json:"asked"`
	Answered  int           `json:"answered"` // at least one question
	Questions []SurveyScore `json:"questions"`
	// Agents and Queues are the averages over all questions.
	Agents map[string]*SurveyScore `json:"-"`
	Queues map[uint]*SurveyScore   `json:"-"`
}

// Surveys reads the surveys asked in a range, of one queue or of all (0).
func Surveys(db *gorm.DB, tenantID, queue uint, from, to time.Time) (SurveyReport, error) {
	out := SurveyReport{Questions: []SurveyScore{}, Agents: map[string]*SurveyScore{}, Queues: map[uint]*SurveyScore{}}
	q := db.Select("id", "queue_id", "agent", "answers").Where("tenant_id = ? AND asked_at >= ? AND asked_at < ?", tenantID, from, to)
	if queue > 0 {
		q = q.Where("queue_id = ?", queue)
	}
	var rows []CallSurvey
	if err := q.Order("id").Find(&rows).Error; err != nil {
		return out, err
	}
	at := map[string]int{}
	for _, r := range rows {
		out.Asked++
		if len(r.Answers) > 0 {
			out.Answered++
		}
		for _, a := range r.Answers {
			i, ok := at[a.Question]
			if !ok {
				i = len(out.Questions)
				at[a.Question] = i
				out.Questions = append(out.Questions, SurveyScore{Name: a.Question})
			}
			out.Questions[i].add(a.Score)
			if out.Agents[r.Agent] == nil {
				out.Agents[r.Agent] = &SurveyScore{}
			}
			out.Agents[r.Agent].add(a.Score)
			if out.Queues[r.QueueID] == nil {
				out.Queues[r.QueueID] = &SurveyScore{}
			}
			out.Queues[r.QueueID].add(a.Score)
		}
	}
	sort.SliceStable(out.Questions, func(i, j int) bool { return out.Questions[i].Answers > out.Questions[j].Answers })
	return out, nil
}

// ForgetSurveyCallers blanks who was asked before cutoff, once it's too long
// ago to matter. The answers stay, for the reports.
func ForgetSurveyCallers(db *gorm.DB, cutoff time.Time) error {
	return db.Model(&CallSurvey{}).Where("asked_at < ? AND caller <> ''", cutoff).Update("caller", "").Error
}
