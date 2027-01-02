package conference

import (
	"callsign/models"
	"callsign/services/esl"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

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
	db *gorm.DB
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
	go s.sweepLoop()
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

	isModerator, ok := s.askPIN(conn, &conf)
	if !ok {
		logger.Warn("Conference: PIN auth failed")
		conn.Execute("playback", "ivr/ivr-access_denied.wav", true)
		conn.Execute("hangup", "NORMAL_CLEARING", false)
		return
	}

	// A room nobody is in isn't on the switch: that's an empty one.
	confName := roomName(domain, conferenceNum)
	room, err := s.GetLiveConference(confName)
	if err != nil {
		if !strings.HasSuffix(err.Error(), "not found") {
			logger.WithError(err).Warn("Conference: could not read the room, its limit and lock are not checked")
		}
		room = &models.LiveConferenceInfo{Name: confName}
	}
	if room.Locked {
		logger.Info("Conference: room is locked")
		conn.Execute("playback", "conference/conf-locked.wav", true)
		conn.Execute("hangup", "NORMAL_CLEARING", false)
		return
	}
	// After the PIN, because only the PIN tells a moderator apart. A
	// moderator is let into a full room: without one, nobody could manage it.
	if conf.MaxMembers > 0 && !isModerator && room.MemberCount >= conf.MaxMembers {
		logger.Infof("Conference full (%d/%d)", room.MemberCount, conf.MaxMembers)
		conn.Execute("playback", "conference/conf-conference_is_full.wav", true)
		conn.Execute("hangup", "NORMAL_CLEARING", false)
		return
	}

	if (room.Recording || conf.RecordConference && models.CanRecord(db, conf.TenantID)) && models.ModuleEnabled(db, conf.TenantID, models.ModuleRecording) &&
		models.AnnounceRecordings(db, conf.TenantID) {
		conn.Execute("playback", esl.RecordingStartedPrompt, true)
	}
	if conf.AnnounceCount {
		switch n := room.MemberCount; {
		case n == 1:
			conn.Execute("playback", "conference/conf-one_other_person_conference.wav", true)
		case n > 1:
			conn.Execute("say", fmt.Sprintf("en number pronounced %d", n), true)
			conn.Execute("playback", "conference/conf-other_persons_conference.wav", true)
		}
	}
	if conn.HungUp() {
		return
	}

	// Set caller info
	conn.Execute("set", "conference_member_nospeak_relax=true", true)
	conn.Execute("set", fmt.Sprintf("effective_caller_id_name=%s", callerName), true)
	conn.Execute("set", fmt.Sprintf("effective_caller_id_number=%s", callerID), true)
	if isModerator {
		conn.Execute("set", "conference_member_flags=moderator", true)
	} else if conf.MuteOnJoin {
		conn.Execute("set", "conference_member_flags=mute", true)
	}

	logger.Infof("Joining conference: %s (moderator=%v)", confName, isModerator)
	session, err := s.join(&conf, confName, &models.ConferenceParticipant{
		UUID: uuid, CallerIDName: callerName, CallerIDNumber: callerID,
		Moderator: isModerator, Muted: conf.MuteOnJoin && !isModerator,
	})
	if err != nil {
		logger.WithError(err).Error("Conference: could not store who joined")
	}
	left := make(chan struct{})
	// Waiting for the moderator isn't worth recording.
	if session != nil && conf.RecordConference && (!conf.WaitsForModerator() || isModerator) {
		go s.recordOnceIn(confName, uuid, left)
	}

	// Returns when they leave: by hanging up, or because they were removed
	// or pressed #, which leaves the call up with nothing on it.
	conn.Execute("conference", joinArg(confName, conf.ID), true)
	close(left)
	if session != nil {
		s.leave(session, uuid)
	}
	logger.Info("Conference: participant left")
	conn.Execute("hangup", "NORMAL_CLEARING", false)
}

// askPIN asks for the room's PIN, if it has one, and reports whether they
// may come in and whether as a moderator. A room with only a moderator PIN
// takes anybody: pressing # alone, or nothing, joins as a participant.
func (s *Service) askPIN(conn *esl.Call, conf *models.Conference) (moderator, ok bool) {
	if conf.PIN == "" && conf.ModeratorPIN == "" {
		return false, true
	}
	for attempt := 0; attempt < 3; attempt++ {
		// Execute returns when the caller has finished entering digits; the
		// completion event carries them.
		ev, err := conn.Execute("read", "0 12 conference/conf-enter_conf_pin.wav conference_pin 6000 #", true)
		if err != nil || conn.HungUp() {
			return false, false
		}
		switch pin := strings.TrimSpace(ev.Get("Variable_conference_pin")); {
		case pin != "" && pin == conf.ModeratorPIN:
			return true, true
		case pin == conf.PIN:
			return false, true
		}
		conn.Execute("playback", "ivr/ivr-that_was_an_invalid_entry.wav", true)
	}
	return false, false
}

// roomName is what FreeSWITCH calls a live conference, and so the name every
// "conference <name> ..." command, session and event uses.
func roomName(domain, number string) string {
	return domain + "-" + number
}

// joinArg is the conference application's argument: the room and, after "@",
// the profile it starts with. Each room has its own (conference.conf).
func joinArg(room string, conferenceID uint) string {
	return room + "@" + models.ConferenceProfile(conferenceID)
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
		// The client reports a "-ERR" reply as an error, line end and all.
		return "", fmt.Errorf("%s", strings.TrimSpace(strings.TrimPrefix(err.Error(), "-ERR")))
	}
	out = strings.TrimSpace(out)
	if msg, failed := strings.CutPrefix(out, "-ERR"); failed {
		return "", fmt.Errorf("%s", strings.TrimSpace(msg))
	}
	return out, nil
}

// ========== Conference Control Methods (called via API) ==========

// ListLive returns the rooms people are in now.
func (s *Service) ListLive() ([]models.LiveConferenceInfo, error) {
	manager := s.Manager()
	if manager == nil || manager.Client == nil {
		return nil, fmt.Errorf("ESL client not connected")
	}
	out, err := manager.Client.API("conference json_list")
	if err != nil {
		return nil, err
	}
	return parseRooms(out)
}

// GetLiveConference returns one room people are in, or an error ending in
// "not found".
func (s *Service) GetLiveConference(confName string) (*models.LiveConferenceInfo, error) {
	out, err := s.command(confName, "json_list")
	if err != nil {
		return nil, err
	}
	rooms, err := parseRooms(out)
	if err != nil {
		return nil, err
	}
	if len(rooms) == 0 {
		return nil, fmt.Errorf("Conference %s not found", confName)
	}
	return &rooms[0], nil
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

// SetFloor gives floor to a member
func (s *Service) SetFloor(confName string, memberID int) error {
	return s.conferenceAction(confName, "floor", strconv.Itoa(memberID))
}

// MuteAll mutes everyone but the moderators.
func (s *Service) MuteAll(confName string) error {
	return s.conferenceAction(confName, "mute", "non_moderator")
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

// switchRoom is a room in "conference json_list".
type switchRoom struct {
	Name      string `json:"conference_name"`
	Members   int    `json:"member_count"`
	RunTime   int    `json:"run_time"`
	Locked    bool   `json:"locked"`
	Recording bool   `json:"recording"`
	WaitMod   bool   `json:"wait_mod"`
	People    []struct {
		Type       string `json:"type"` // caller or recording_node
		RecordPath string `json:"record_path"`
		ID         int    `json:"id"`
		UUID       string `json:"uuid"`
		Name       string `json:"caller_id_name"`
		Number     string `json:"caller_id_number"`
		In         int    `json:"join_time"` // seconds in the room
		Energy     int    `json:"energy"`
		Flags      struct {
			Hear      bool `json:"can_hear"`
			Speak     bool `json:"can_speak"`
			Talking   bool `json:"talking"`
			Video     bool `json:"has_video"`
			Floor     bool `json:"has_floor"`
			Moderator bool `json:"is_moderator"`
		} `json:"flags"`
	} `json:"members"`
}

func parseRooms(out string) ([]models.LiveConferenceInfo, error) {
	var rooms []switchRoom
	if err := json.Unmarshal([]byte(out), &rooms); err != nil {
		return nil, fmt.Errorf("unexpected reply from the switch: %w", err)
	}
	list := make([]models.LiveConferenceInfo, 0, len(rooms))
	for _, r := range rooms {
		info := models.LiveConferenceInfo{Name: r.Name, Locked: r.Locked, Recording: r.Recording,
			RunTime: r.RunTime, Members: []models.LiveConferenceMember{}}
		moderated := false
		for _, m := range r.People {
			if m.Type == "recording_node" {
				info.RecordingPath = m.RecordPath
			}
			if m.Type != "caller" {
				continue
			}
			moderated = moderated || m.Flags.Moderator
			info.Members = append(info.Members, models.LiveConferenceMember{
				ID: m.ID, UUID: m.UUID, CallerIDName: m.Name, CallerIDNumber: m.Number,
				Muted: !m.Flags.Speak, Deaf: !m.Flags.Hear, Talking: m.Flags.Talking, Floor: m.Flags.Floor,
				Video: m.Flags.Video, Moderator: m.Flags.Moderator, EnergyLevel: m.Energy, Seconds: m.In,
			})
		}
		info.MemberCount = len(info.Members)
		info.WaitingForModerator = r.WaitMod && !moderated
		list = append(list, info)
	}
	return list, nil
}
