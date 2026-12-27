package conference

import (
	"callsign/models"
	"callsign/services/esl"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

const (
	ServiceName = "conference"
)

// Service implements the conference room ESL module with control capabilities
type Service struct {
	*esl.BaseService
	db       *gorm.DB
	sessions sync.Map // map[string]*models.ConferenceSession - active sessions by name
}

// New creates a new conference service
func New(db *gorm.DB) *Service {
	return &Service{
		BaseService: esl.NewBaseService(ServiceName),
		db:          db,
	}
}

// Init initializes the conference service
func (s *Service) Init(manager *esl.Manager) error {
	if err := s.BaseService.Init(manager); err != nil {
		return err
	}
	log.Info("Conference service initialized with control capabilities")
	return nil
}

// Handle processes incoming conference connections
func (s *Service) Handle(conn *esl.Call, ev *eventsocket.Event) {
	defer conn.Close()

	manager := s.Manager()
	if manager == nil {
		log.Error("Conference: manager not initialized")
		return
	}

	// The dispatcher has already sent "connect"; ev is its reply.
	uuid := ev.Get("Unique-Id")
	callerID := ev.Get("Caller-Caller-Id-Number")
	callerName := ev.Get("Caller-Caller-Id-Name")
	conferenceNum := ev.Get("Caller-Destination-Number")
	domain := ev.Get("Variable_domain_name")
	tenantIDStr := ev.Get("Variable_tenant_id")

	logger := log.WithFields(log.Fields{
		"uuid":       uuid,
		"caller":     callerID,
		"conference": conferenceNum,
		"domain":     domain,
	})
	logger.Info("Conference: incoming participant")

	// myevents and linger are set up by esl.NewCall.

	// Answer the call
	conn.Execute("answer", "", true)

	// Look up conference config from DB
	var conf models.Conference
	db := manager.DB
	// Scoped to the caller's tenant: conference numbers repeat across
	// tenants, and the row carries the PINs.
	if err := db.Joins("JOIN tenants ON tenants.id = conferences.tenant_id").
		Where("tenants.domain = ? AND conferences.extension = ? AND conferences.enabled = ?", domain, conferenceNum, true).
		First(&conf).Error; err != nil {
		logger.Warnf("Conference not found for extension %s", conferenceNum)
		conn.Execute("playback", "ivr/ivr-call_cannot_be_completed_as_dialed.wav", true)
		conn.Execute("hangup", "", false)
		return
	}

	// ---------- PIN Authentication ----------
	isModerator := false
	if conf.PIN != "" || conf.ModeratorPIN != "" {
		authenticated := false
		for attempt := 0; attempt < 3; attempt++ {
			// Collect PIN
			// Execute returns when the caller has finished entering digits;
			// the completion event carries the collected value.
			ev, err := conn.Execute("play_and_get_digits",
				"4 10 1 5000 # conference/conf-pin.wav ivr/ivr-that_was_an_invalid_entry.wav pin \\d+ 5000",
				true)
			if err != nil {
				break
			}
			enteredPIN := strings.TrimSpace(ev.Get("Variable_pin"))
			if enteredPIN == "" || enteredPIN == "_undef_" {
				continue
			}

			// Check moderator PIN first
			if conf.ModeratorPIN != "" && enteredPIN == conf.ModeratorPIN {
				isModerator = true
				authenticated = true
				logger.Info("Conference: authenticated as moderator")
				break
			}

			// Check participant PIN
			if conf.PIN != "" && enteredPIN == conf.PIN {
				authenticated = true
				logger.Info("Conference: authenticated as participant")
				break
			}
		}

		if !authenticated {
			logger.Warn("Conference: PIN auth failed")
			conn.Execute("playback", "ivr/ivr-access_denied.wav", true)
			conn.Execute("hangup", "NORMAL_CLEARING", false)
			return
		}
	}

	// ---------- Max Participant Enforcement ----------
	// After the PIN, because only the PIN tells a moderator apart. A
	// moderator is let into a full room: without one, nobody could manage it.
	confName := roomName(domain, conferenceNum)
	if conf.MaxMembers > 0 && !isModerator {
		currentCount := s.getConferenceMemberCount(confName)
		if currentCount >= conf.MaxMembers {
			logger.Infof("Conference full (%d/%d)", currentCount, conf.MaxMembers)
			conn.Execute("playback", "conference/conf-conference_is_full.wav", true)
			conn.Execute("hangup", "NORMAL_CLEARING", false)
			return
		}
	}

	// Get or create session
	tenantID, _ := strconv.ParseUint(tenantIDStr, 10, 32)
	session := s.getOrCreateSession(confName, uint(tenantID))

	// ---------- Build Conference Flags ----------
	var flags []string
	if isModerator {
		flags = append(flags, "moderator")
	}
	if conf.MuteOnJoin && !isModerator {
		flags = append(flags, "mute")
	}
	if conf.WaitForModerator && !isModerator {
		flags = append(flags, "wait-mod")
	}

	// Set caller info
	conn.Execute("set", "conference_member_nospeak_relax=true", true)
	conn.Execute("set", fmt.Sprintf("effective_caller_id_name=%s", callerName), true)
	conn.Execute("set", fmt.Sprintf("effective_caller_id_number=%s", callerID), true)

	if isModerator {
		conn.Execute("set", "conference_member_flags=moderator", true)
	}
	if conf.MuteOnJoin && !isModerator {
		conn.Execute("set", "conference_member_flags=mute", true)
	}

	logger.Infof("Joining conference: %s (moderator=%v)", confName, isModerator)

	// ---------- Auto-Recording ----------
	if conf.RecordConference {
		recordPath := fmt.Sprintf("/var/lib/freeswitch/recordings/%s/conference_%s_%s.wav",
			domain, conferenceNum, time.Now().Format("20060102_150405"))
		conn.Execute("set", fmt.Sprintf("conference_auto_record=%s", recordPath), true)
		s.db.Model(session).Updates(map[string]interface{}{
			"recording":      true,
			"recording_path": recordPath,
		})
	}

	// Join the conference (blocks until hangup)
	// The conference application runs until the member leaves, so run it in
	// the background and track conference events live meanwhile.
	go conn.Execute("conference", joinArg(confName, conf.ProfileName), true)

	// Wait for hangup and track events
	for {
		ev, err := conn.ReadEvent()
		if err != nil {
			break
		}
		eventName := ev.Get("Event-Name")

		switch eventName {
		case "CHANNEL_HANGUP_COMPLETE":
			s.handleParticipantLeave(session, uuid)
			logger.Info("Conference: participant left")
			return
		case "CUSTOM":
			subclass := ev.Get("Event-Subclass")
			if strings.HasPrefix(subclass, "conference::") {
				s.handleConferenceEvent(session, ev)
			}
		}
	}
}

// roomName is what FreeSWITCH calls a live conference, and so the name every
// "conference <name> ..." command, session and event uses.
func roomName(domain, number string) string {
	return domain + "-" + number
}

// joinArg is the conference application's argument: the room and, after "@",
// the profile it starts with. The profile is not part of the room's name.
func joinArg(room, profile string) string {
	if profile == "" {
		profile = "default"
	}
	return room + "@" + profile
}

// command runs "conference <room> <args>". FreeSWITCH reports a missing room
// or member in the reply, not as a failed command. A profile on the end of
// confName, as older sessions were stored with, is dropped.
func (s *Service) command(confName, args string) (string, error) {
	manager := s.Manager()
	if manager == nil || manager.Client == nil {
		return "", fmt.Errorf("ESL client not connected")
	}
	room, _, _ := strings.Cut(confName, "@")
	out, err := manager.Client.API(strings.TrimSpace("conference " + room + " " + args))
	if err != nil {
		return "", err
	}
	out = strings.TrimSpace(out)
	if msg, failed := strings.CutPrefix(out, "-ERR"); failed {
		return "", fmt.Errorf("%s", strings.TrimSpace(msg))
	}
	return out, nil
}

// getConferenceMemberCount returns the current number of participants. A
// room nobody is in doesn't exist, which counts as 0.
func (s *Service) getConferenceMemberCount(confName string) int {
	out, err := s.command(confName, "list count")
	if err != nil {
		if !strings.HasSuffix(err.Error(), "not found") {
			log.WithError(err).WithField("conference", confName).Warn("Conference: could not count participants, limit not applied")
		}
		return 0
	}
	count, _ := strconv.Atoi(out)
	return count
}

// getOrCreateSession gets or creates a conference session
func (s *Service) getOrCreateSession(confName string, tenantID uint) *models.ConferenceSession {
	if val, ok := s.sessions.Load(confName); ok {
		return val.(*models.ConferenceSession)
	}

	session := &models.ConferenceSession{
		ConferenceName: confName,
		TenantID:       tenantID,
		StartTime:      time.Now(),
	}

	if s.db != nil {
		s.db.Create(session)
	}

	s.sessions.Store(confName, session)
	return session
}

// handleParticipantLeave marks participant as left
func (s *Service) handleParticipantLeave(session *models.ConferenceSession, uuid string) {
	if s.db == nil {
		return
	}

	now := time.Now()
	s.db.Model(&models.ConferenceParticipant{}).
		Where("session_id = ? AND uuid = ? AND leave_time IS NULL", session.ID, uuid).
		Update("leave_time", now)

	// Update session member count
	var activeCount int64
	s.db.Model(&models.ConferenceParticipant{}).
		Where("session_id = ? AND leave_time IS NULL", session.ID).
		Count(&activeCount)

	s.db.Model(session).Update("member_count", activeCount)

	// End session if empty
	if activeCount == 0 {
		s.db.Model(session).Update("end_time", now)
		s.sessions.Delete(session.ConferenceName)
	}
}

// handleConferenceEvent processes conference-specific events
func (s *Service) handleConferenceEvent(session *models.ConferenceSession, ev *eventsocket.Event) {
	action := ev.Get("Action")

	switch action {
	case "add-member":
		s.handleMemberAdd(session, ev)
	case "del-member":
		s.handleMemberDel(session, ev)
	case "start-talking":
		s.updateMemberState(session, ev, "talking", true)
	case "stop-talking":
		s.updateMemberState(session, ev, "talking", false)
	case "mute-member":
		s.updateMemberState(session, ev, "muted", true)
	case "unmute-member":
		s.updateMemberState(session, ev, "muted", false)
	case "lock":
		s.db.Model(session).Update("locked", true)
	case "unlock":
		s.db.Model(session).Update("locked", false)
	case "start-recording":
		s.db.Model(session).Updates(map[string]interface{}{
			"recording":      true,
			"recording_path": ev.Get("Path"),
		})
	case "stop-recording":
		s.db.Model(session).Update("recording", false)
	}
}

func (s *Service) handleMemberAdd(session *models.ConferenceSession, ev *eventsocket.Event) {
	if s.db == nil {
		return
	}

	memberID, _ := strconv.Atoi(ev.Get("Member-Id"))
	participant := &models.ConferenceParticipant{
		SessionID:      session.ID,
		TenantID:       session.TenantID,
		MemberID:       memberID,
		UUID:           ev.Get("Unique-Id"),
		CallerIDName:   ev.Get("Caller-Caller-Id-Name"),
		CallerIDNumber: ev.Get("Caller-Caller-Id-Number"),
		JoinTime:       time.Now(),
	}

	s.db.Create(participant)

	// Update session stats
	var count int64
	s.db.Model(&models.ConferenceParticipant{}).
		Where("session_id = ? AND leave_time IS NULL", session.ID).
		Count(&count)

	updates := map[string]interface{}{
		"member_count": count,
		"total_joins":  gorm.Expr("total_joins + 1"),
	}
	if int(count) > session.MaxMembers {
		updates["max_members"] = count
	}
	s.db.Model(session).Updates(updates)
}

func (s *Service) handleMemberDel(session *models.ConferenceSession, ev *eventsocket.Event) {
	uuid := ev.Get("Unique-Id")
	s.handleParticipantLeave(session, uuid)
}

func (s *Service) updateMemberState(session *models.ConferenceSession, ev *eventsocket.Event, field string, value bool) {
	if s.db == nil {
		return
	}
	uuid := ev.Get("Unique-Id")
	s.db.Model(&models.ConferenceParticipant{}).
		Where("session_id = ? AND uuid = ? AND leave_time IS NULL", session.ID, uuid).
		Update(field, value)
}

// ========== Conference Control Methods (called via API) ==========

// ListLive returns list of active conferences from FreeSWITCH
func (s *Service) ListLive() ([]models.LiveConferenceInfo, error) {
	manager := s.Manager()
	if manager == nil || manager.Client == nil {
		return nil, fmt.Errorf("ESL client not connected")
	}

	result, err := manager.Client.API("conference list")
	if err != nil {
		return nil, err
	}

	// Parse conference list
	return parseConferenceList(result), nil
}

// GetLiveConference returns live conference info
func (s *Service) GetLiveConference(confName string) (*models.LiveConferenceInfo, error) {
	out, err := s.command(confName, "list")
	if err != nil {
		return nil, err
	}
	room, _, _ := strings.Cut(confName, "@")
	return parseConferenceMembers(room, out), nil
}

// MuteMember mutes a conference member
func (s *Service) MuteMember(confName string, memberID int) error {
	return s.conferenceAction(confName, "mute", strconv.Itoa(memberID))
}

// UnmuteMember unmutes a conference member
func (s *Service) UnmuteMember(confName string, memberID int) error {
	return s.conferenceAction(confName, "unmute", strconv.Itoa(memberID))
}

// DeafMember makes a member deaf
func (s *Service) DeafMember(confName string, memberID int) error {
	return s.conferenceAction(confName, "deaf", strconv.Itoa(memberID))
}

// UndeafMember removes deaf from member
func (s *Service) UndeafMember(confName string, memberID int) error {
	return s.conferenceAction(confName, "undeaf", strconv.Itoa(memberID))
}

// KickMember kicks a member from conference
func (s *Service) KickMember(confName string, memberID int) error {
	return s.conferenceAction(confName, "kick", strconv.Itoa(memberID))
}

// LockConference locks the conference
func (s *Service) LockConference(confName string) error {
	return s.conferenceAction(confName, "lock", "")
}

// UnlockConference unlocks the conference
func (s *Service) UnlockConference(confName string) error {
	return s.conferenceAction(confName, "unlock", "")
}

// StartRecording starts recording the conference
func (s *Service) StartRecording(confName, path string) error {
	return s.conferenceAction(confName, "recording", "start", path)
}

// StopRecording stops recording
func (s *Service) StopRecording(confName string) error {
	return s.conferenceAction(confName, "recording", "stop")
}

// SetFloor gives floor to a member
func (s *Service) SetFloor(confName string, memberID int) error {
	return s.conferenceAction(confName, "floor", strconv.Itoa(memberID))
}

// MuteAll mutes all participants
func (s *Service) MuteAll(confName string) error {
	return s.conferenceAction(confName, "mute", "all")
}

// UnmuteAll unmutes all participants
func (s *Service) UnmuteAll(confName string) error {
	return s.conferenceAction(confName, "unmute", "all")
}

// conferenceAction executes a conference API command
func (s *Service) conferenceAction(confName string, args ...string) error {
	_, err := s.command(confName, strings.Join(args, " "))
	return err
}

// Helper functions to parse FreeSWITCH conference output

// conferenceHeadRe matches the line "conference list" starts each room with:
// "+OK Conference <name> (2 members rate: 16000 locked flags: ...)".
var conferenceHeadRe = regexp.MustCompile(`^(?:\+OK )?Conference (\S+) \((\d+) members? (.*)\)$`)

// parseConferenceList reads "conference list": a head line per room, each
// followed by its members.
func parseConferenceList(output string) []models.LiveConferenceInfo {
	conferences := []models.LiveConferenceInfo{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if m := conferenceHeadRe.FindStringSubmatch(line); m != nil {
			info := models.LiveConferenceInfo{Name: m[1], Members: []models.LiveConferenceMember{}}
			info.MemberCount, _ = strconv.Atoi(m[2])
			_, flags, _ := strings.Cut(m[3], "flags: ")
			info.Locked = hasFlag(flags, "locked")
			conferences = append(conferences, info)
			continue
		}
		if member, ok := parseConferenceMember(line); ok && len(conferences) > 0 {
			last := &conferences[len(conferences)-1]
			last.Members = append(last.Members, member)
		}
	}
	return conferences
}

func parseConferenceMembers(confName, output string) *models.LiveConferenceInfo {
	info := &models.LiveConferenceInfo{
		Name:    confName,
		Members: []models.LiveConferenceMember{},
	}
	for _, line := range strings.Split(output, "\n") {
		if member, ok := parseConferenceMember(strings.TrimSpace(line)); ok {
			info.Members = append(info.Members, member)
		}
	}
	info.MemberCount = len(info.Members)
	return info
}

// parseConferenceMember reads one member line:
// id;channel name;uuid;caller name;caller number;flags;volume in;out;energy.
// The flags say what a member can do, so a muted one lacks "speak".
func parseConferenceMember(line string) (models.LiveConferenceMember, bool) {
	parts := strings.Split(line, ";")
	if len(parts) < 6 {
		return models.LiveConferenceMember{}, false
	}
	id, err := strconv.Atoi(parts[0])
	if err != nil {
		return models.LiveConferenceMember{}, false
	}
	flags := parts[5]
	member := models.LiveConferenceMember{
		ID:             id,
		UUID:           parts[2],
		CallerIDName:   parts[3],
		CallerIDNumber: parts[4],
		Muted:          !hasFlag(flags, "speak"),
		Deaf:           !hasFlag(flags, "hear"),
		Talking:        hasFlag(flags, "talking"),
		Floor:          hasFlag(flags, "floor"),
		Video:          hasFlag(flags, "video"),
	}
	if len(parts) >= 9 {
		member.EnergyLevel, _ = strconv.Atoi(parts[8])
	}
	return member, true
}

func hasFlag(flags, flag string) bool {
	return slices.Contains(strings.Split(flags, "|"), flag)
}
