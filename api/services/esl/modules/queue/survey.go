package queue

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/queuecallback"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
)

// surveyVar is the queue whose survey a caller gets, by its id.
const surveyVar = "callsign_survey_queue"

// surveyCall is a caller whose agent hung up, back from the switch.
func (s *Service) surveyCall(conn *esl.Call, call *eventsocket.Event, tenantID uint, domain string, logger *log.Entry) {
	db := s.Manager().DB
	conn.Execute("unset", "transfer_after_bridge", true)
	agentLeg := call.Get("Variable_cc_agent_uuid")
	if last := call.Get("Variable_last_bridge_to"); agentLeg == "" || last != agentLeg {
		logger.Info("Queue: the agent put the caller through to someone else, no survey")
		conn.Execute("hangup", "NORMAL_CLEARING", false)
		return
	}
	var queue models.Queue
	if err := db.Where("id = ? AND tenant_id = ?", call.Get("Variable_"+surveyVar), tenantID).First(&queue).Error; err != nil {
		logger.WithError(err).Warn("Queue: couldn't read the survey")
		conn.Execute("hangup", "NORMAL_CLEARING", false)
		return
	}
	who := call.Get("Variable_" + models.CallbackVar) // who the queue rang back
	if who == "" {
		who = queuecallback.Target(db, tenantID, caller(db, tenantID, domain, call))
	}
	s.survey(conn, &queue, call.Get("Unique-Id"), who, switchAgent(call.Get("Variable_cc_agent")), logger)
}

// survey asks a caller the queue's questions once their agent has hung up, and
// then ends the call. who tells callers apart (queuecallback.Target); without
// it, or if they were asked lately, nothing is asked. The caller must have been
// kept when the agent left (surveyCall and Returning.Keep).
func (s *Service) survey(conn *esl.Call, queue *models.Queue, call, who, agent string, logger *log.Entry) {
	if !queue.SurveyOn || conn.HungUp() {
		return
	}
	manager := s.Manager()
	// The agent may have put them through to someone, and a caller who hung up
	// themself may not be gone yet.
	conn.Execute("sleep", "500", true)
	if conn.HungUp() || !alone(manager, call) {
		return
	}
	defer conn.Execute("hangup", "NORMAL_CLEARING", false)
	asked, err := models.StartSurvey(manager.DB, queue, call, who, agent, time.Now())
	if err != nil {
		logger.WithError(err).Error("Queue: couldn't start the survey")
		return
	}
	if asked == nil {
		return
	}
	conn.Execute("stop_record_session", "all", true)
	for i, q := range queue.SurveyQuestions {
		score := s.ask(conn, queue.TenantID, i, q)
		if score == 0 {
			if !conn.HungUp() && len(asked.Answers) == 0 {
				models.LogCallStep(manager.DB, queue.TenantID, call, models.StepKey, "Survey: no answer", "")
			}
			break
		}
		if err := asked.Answer(manager.DB, q.Name, score); err != nil {
			logger.WithError(err).Error("Queue: couldn't save a survey answer")
			break
		}
		models.LogCallStep(manager.DB, queue.TenantID, call, models.StepKey, fmt.Sprintf("Survey: %s %d of %d", q.Name, score, models.SurveyTop), "")
	}
	if len(asked.Answers) > 0 {
		conn.Execute("playback", "ivr/ivr-thank_you.wav", true)
	}
}

// ask plays a question, a second time if need be, and returns the answer, 0
// without one.
func (s *Service) ask(conn *esl.Call, tenantID uint, n int, q models.SurveyQuestion) int {
	manager := s.Manager()
	file := ""
	if q.Sound != "" {
		file = manager.Sound(conn, tenantID, q.Sound, func(string) string { return "" })
	}
	if file == "" && q.Text != "" {
		file = manager.TTS.Say(tenantID, "", q.Text).File()
	}
	if file == "" {
		return 0
	}
	for try := 1; try <= 2 && !conn.HungUp(); try++ {
		// A variable for each try: one that timed out leaves what was there.
		v := fmt.Sprintf("survey_%d_%d", n+1, try)
		ev, err := conn.Execute("play_and_get_digits", fmt.Sprintf("1 1 1 7000 # %s silence_stream://250 %s \\d 2000", conn.PromptArg(file), v), true)
		if err != nil {
			return 0
		}
		key := strings.TrimSpace(ev.Get("Variable_" + v))
		if score, err := strconv.Atoi(key); err == nil && score >= 1 && score <= models.SurveyTop {
			return score
		} else if err == nil && try == 1 {
			conn.Execute("playback", "ivr/ivr-that_was_an_invalid_entry.wav", true)
		}
	}
	return 0
}

// alone reports whether the call is there and isn't connected to anyone.
func alone(m *esl.Manager, call string) bool {
	if m.Client == nil {
		return true // a test
	}
	out, err := m.API("uuid_dump " + call)
	if err != nil || strings.HasPrefix(strings.TrimSpace(out), "-ERR") {
		return false
	}
	for _, l := range strings.Split(out, "\n") {
		if v, ok := strings.CutPrefix(l, "Channel-State:"); ok && strings.TrimSpace(v) != "CS_EXECUTE" {
			return false
		}
	}
	return true
}
