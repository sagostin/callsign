package handlers

import (
	"strings"
	"sync"
	"time"

	"callsign/models"
	"callsign/services/esl"
	"callsign/services/transcription"
)

// LiveCaptions sends live transcript lines to the notification sockets of
// the people who may see the call: the tenant's admins, and a plain user
// only on a call of their own extension (the rule of checkChannel).
type LiveCaptions struct {
	h *Handler
	// vars reads a channel variable (h.channelVar; tests replace it).
	vars func(uuid, name string) string
	// leg reads a leg, nil when it's gone (esl.GetLegInfo; tests replace it).
	leg func(uuid string) esl.LegInfo
	now func() time.Time

	mu    sync.Mutex
	calls map[string]*captionCall
}

// captionCall is what a call's lines need, read from FreeSWITCH.
type captionCall struct {
	speakers [2]string // the left and right tracks' labels, read once
	captionParties
	read time.Time // when the parties were
}

// captionParties are who is on the call. They change when it's transferred.
type captionParties struct {
	extensions []uint // for the audience
	// sipCalls are the SIP Call-IDs of the left and right parties' phones,
	// by which a softphone knows its own call; "" for someone outside.
	sipCalls [2]string
	names    [2]string // of those that are an extension: its own, or its number
}

// partiesFor is how long who is on a call is taken as still so: someone who
// transferred it away soon stops getting its lines.
const partiesFor = 5 * time.Second

// LiveCaptions makes the sink for the live transcriber.
func (h *Handler) LiveCaptions() *LiveCaptions {
	leg := func(uuid string) esl.LegInfo {
		if h.ESLManager == nil {
			return nil
		}
		return esl.GetLegInfo(h.ESLManager, uuid)
	}
	return &LiveCaptions{h: h, vars: h.channelVar, leg: leg, now: time.Now, calls: map[string]*captionCall{}}
}

var _ transcription.LiveSink = (*LiveCaptions)(nil)

// Segment sends one line as it comes.
func (lc *LiveCaptions) Segment(tenantID uint, seg transcription.LiveSegment) {
	c := lc.call(tenantID, seg.CallUUID)
	speaker := ""
	if seg.Track >= 0 && seg.Track < 2 {
		speaker = c.speakers[seg.Track]
	}
	lc.send(tenantID, c, "transcript", map[string]interface{}{
		"call_uuid": seg.CallUUID, "track": seg.Track, "speaker": speaker,
		"start": seg.Start, "end": seg.End, "text": seg.Text, "id": seg.ID, "final": seg.Final,
		"sip_calls": c.sipCalls,
	})
}

// Speakers names the call's two tracks, for the saved transcript.
func (lc *LiveCaptions) Speakers(tenantID uint, callUUID string) [2]string {
	return lc.call(tenantID, callUUID).speakers
}

// Ended says the call's captions are over.
func (lc *LiveCaptions) Ended(tenantID uint, callUUID string, segs []transcription.LiveSegment) {
	c := lc.call(tenantID, callUUID)
	lc.mu.Lock()
	delete(lc.calls, callUUID)
	lc.mu.Unlock()
	lc.send(tenantID, c, "transcript_end", map[string]interface{}{"call_uuid": callUUID, "lines": len(segs), "sip_calls": c.sipCalls})
}

func (lc *LiveCaptions) send(tenantID uint, c captionCall, kind string, data map[string]interface{}) {
	if lc.h.NotificationManager == nil {
		return
	}
	lc.h.NotificationManager.NotifyCall(tenantID, c.extensions, NotificationMessage{Type: kind, Data: data})
}

// call is what a call's lines need: the party names as they were at its
// first line, and who is on it now.
func (lc *LiveCaptions) call(tenantID uint, callUUID string) captionCall {
	lc.mu.Lock()
	old := lc.calls[callUUID]
	lc.mu.Unlock()
	if old != nil && lc.now().Sub(old.read) < partiesFor {
		return *old
	}
	get := func(name string) string { return lc.vars(callUUID, name) }
	c := &captionCall{read: lc.now()}
	parties, ok := lc.parties(tenantID, callUUID, get)
	switch {
	case old == nil:
		c.speakers, c.captionParties = speakerLabels(get), parties
		for i, name := range parties.names {
			if name != "" { // a browser's caller ID can be its sign-in
				c.speakers[i] = name
			}
		}
	case ok:
		c.speakers, c.captionParties = old.speakers, parties
	default: // the call is over, or FreeSWITCH can't be asked: as it was
		c.speakers, c.captionParties = old.speakers, old.captionParties
	}
	lc.mu.Lock()
	lc.calls[callUUID] = c
	lc.mu.Unlock()
	return *c
}

// parties reads who is on the call from its two legs; ok is false when its
// leg can't be read.
func (lc *LiveCaptions) parties(tenantID uint, callUUID string, get func(string) string) (p captionParties, ok bool) {
	var nums []string
	if own := lc.leg(callUUID); own != nil {
		ok = true
		for i, leg := range []esl.LegInfo{own, lc.leg(own.Peer())} {
			if ext := leg.Extension(); ext != "" {
				nums = append(nums, ext)
				p.sipCalls[i] = leg["variable_sip_call_id"]
				var e models.Extension
				lc.h.DB.Select("effective_caller_id_name").Where("tenant_id = ? AND extension = ?", tenantID, ext).Limit(1).Find(&e)
				p.names[i] = firstNonEmpty(e.EffectiveCallerIDName, ext)
			}
		}
	}
	if len(nums) == 0 { // the rule of checkChannel
		for _, n := range []string{get("user_name"), get("dialed_user"), get("caller_id_number")} {
			if n != "" {
				nums = append(nums, n)
			}
		}
	}
	if len(nums) > 0 {
		lc.h.DB.Model(&models.Extension{}).Where("tenant_id = ? AND extension IN ?", tenantID, nums).
			Pluck("id", &p.extensions)
	}
	return p, ok
}

// speakerLabels names the two tracks of a leg's stream. The left track is
// what the leg's own phone or trunk sends; the right is what it hears.
// On a calling (inbound) leg the left party is the caller; on a called
// (outbound) leg it's the one called.
func speakerLabels(get func(string) string) [2]string {
	caller := firstNonEmpty(get("caller_id_name"), get("caller_id_number"))
	called := firstNonEmpty(get("callee_id_name"), get("callee_id_number"), get("destination_number"))
	if isPlaceholderName(caller) {
		caller = firstNonEmpty(get("caller_id_number"))
	}
	if isPlaceholderName(called) {
		called = firstNonEmpty(get("callee_id_number"), get("destination_number"))
	}
	left, right := firstNonEmpty(caller, "Caller"), firstNonEmpty(called, "Called party")
	if get("direction") == "outbound" {
		left, right = firstNonEmpty(called, "Called party"), firstNonEmpty(caller, "Caller")
	}
	return [2]string{left, right}
}

// isPlaceholderName is a caller ID name that says nothing.
func isPlaceholderName(s string) bool {
	switch strings.ToLower(s) {
	case "outbound call", "unknown", "anonymous", "_undef_":
		return true
	}
	return false
}

func firstNonEmpty(v ...string) string {
	for _, s := range v {
		if strings.TrimSpace(s) != "" {
			return strings.TrimSpace(s)
		}
	}
	return ""
}

// NotifyCall sends a message about a call to the tenant's admins and to
// the users of the call's extensions, and to no one else. A system admin
// with no tenant gets every tenant's.
func (m *NotificationManager) NotifyCall(tenantID uint, extensions []uint, msg NotificationMessage) {
	msg.Timestamp = time.Now().Format(time.RFC3339)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for client := range m.clients {
		if callAudience(client, tenantID, extensions) {
			select {
			case client.send <- msg:
			default: // skip slow clients
			}
		}
	}
}

func callAudience(c *NotificationClient, tenantID uint, extensions []uint) bool {
	if !c.authenticated {
		return false
	}
	if c.role == string(models.RoleSystemAdmin) && c.tenantID == 0 {
		return true
	}
	return audience(c, tenantID, extensions, models.AreaLive)
}
