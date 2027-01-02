package models

import (
	"strings"
	"testing"
	"time"
)

func TestPriorityScores(t *testing.T) {
	for _, p := range []string{"", PriorityHigh, PriorityUrgent} {
		if got := PriorityOfScore(int64(PriorityScore(p)) + 5000); got != p {
			t.Errorf("%q came back as %q", p, got)
		}
	}
	if QueueOfSwitch("Sales~s12@a.test") != "Sales@a.test" || QueueOfSwitch("Sales@a.test") != "Sales@a.test" ||
		!IsSkillQueue("Sales~s12", "Sales") || IsSkillQueue("Sales~s12", "Sal") || IsSkillQueue("Sales", "Sales") || ValidQueueName("Sales~s1") {
		t.Error("queue names on the switch")
	}
}

func TestSaveQueueSkills(t *testing.T) {
	db := destinationsDB(t)
	if err := db.AutoMigrate(&QueueSkill{}, &QueueSkillAgent{}); err != nil {
		t.Fatal(err)
	}
	ours, theirs := Extension{TenantID: 1, Extension: "1901", Enabled: true}, Extension{TenantID: 2, Extension: "1902", Enabled: true}
	mustCreate(t, db, &ours)
	mustCreate(t, db, &theirs)
	save := func(list ...QueueSkill) string {
		if err := SaveQueueSkills(db, 1, list); err != nil {
			return err.Error()
		}
		return ""
	}
	if got := save(QueueSkill{Name: "  Spanish "}, QueueSkill{Name: "spanish"}); !strings.Contains(got, "twice") {
		t.Errorf("twice: %q", got)
	}
	if got := save(QueueSkill{Name: "Spanish", ExtensionIDs: []uint{theirs.ID}}); !strings.Contains(got, "isn't one of your") {
		t.Errorf("another tenant's: %q", got)
	}
	if got := save(QueueSkill{Name: " Spanish ", ExtensionIDs: []uint{ours.ID, ours.ID}}); got != "" {
		t.Fatal(got)
	}
	list, _ := QueueSkills(db, 1)
	if len(list) != 1 || list[0].Name != "Spanish" || len(list[0].ExtensionIDs) != 1 {
		t.Fatalf("%+v", list)
	}
	id := list[0].ID
	n := Destination{TenantID: 1, DestinationNumber: "+15125550177", DestinationType: DestQueue, DestinationTarget: "8000", Enabled: true}
	n.QueueSkillID = &id
	mustCreate(t, db, &n)
	if got := save(); !strings.Contains(got, "+15125550177") {
		t.Errorf("one in use went: %q", got)
	}
	if got := save(QueueSkill{ID: id, Name: "Español"}); got != "" {
		t.Error(got)
	}
	if list, _ = QueueSkills(db, 1); len(list) != 1 || list[0].ID != id || len(list[0].ExtensionIDs) != 0 {
		t.Errorf("%+v", list)
	}
	w := QueueWants{QueueSkillID: &id}
	if w.Check(db, 1) != nil || w.Check(db, 2) == nil || (&QueueWants{QueuePriority: "asap"}).Check(db, 1) == nil {
		t.Error("check")
	}
}

func TestSurvey(t *testing.T) {
	db := destinationsDB(t)
	if err := db.AutoMigrate(&CallSurvey{}); err != nil {
		t.Fatal(err)
	}
	s := QueueSurvey{SurveyOn: true, SurveyDays: 30}
	if s.CheckSurvey(db, 1, QueueSurvey{}) == nil {
		t.Error("on without a question")
	}
	s.SurveyQuestions = []SurveyQuestion{{Name: "Help", Text: "How much did we help?"}, {Name: "help", Text: "x"}}
	if s.CheckSurvey(db, 1, QueueSurvey{}) == nil {
		t.Error("the same name twice")
	}
	s.SurveyQuestions = s.SurveyQuestions[:1]
	if err := s.CheckSurvey(db, 1, QueueSurvey{}); err != nil {
		t.Fatal(err)
	}
	q := &Queue{ID: 4, TenantID: 1, QueueSurvey: s}
	now := time.Now()
	ask := func(call, who, agent string, at time.Time, score int) bool {
		t.Helper()
		got, err := StartSurvey(db, q, call, who, agent, at)
		if err != nil {
			t.Fatal(err)
		}
		if got != nil && score > 0 {
			if err := got.Answer(db, "Help", score); err != nil {
				t.Fatal(err)
			}
		}
		return got != nil
	}
	if !ask("a", "+1", "1001", now.AddDate(0, 0, -31), 5) || !ask("b", "+1", "1001", now, 2) || ask("c", "+1", "1001", now, 1) || ask("d", "", "1001", now, 1) || !ask("e", "+2", "1002", now, 0) {
		t.Error("who is asked")
	}
	r, err := Surveys(db, 1, 0, now.AddDate(0, 0, -40), now.Add(time.Minute))
	if err != nil || r.Asked != 3 || r.Answered != 2 || len(r.Questions) != 1 || r.Questions[0].Average != 3.5 || r.Agents["1001"].Answers != 2 || r.Agents["1002"] != nil || r.Queues[4].Average != 3.5 {
		t.Errorf("%+v %v", r, err)
	}
	if of, _ := SurveysOf(db, 1, []string{"b", "e"}); len(of) != 1 || of["b"][0].Score != 2 {
		t.Errorf("%+v", of)
	}
}
