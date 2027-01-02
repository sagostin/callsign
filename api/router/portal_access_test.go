package router

import (
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"callsign/config"
	"callsign/models"

	"github.com/google/uuid"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// What a portal route must do with another user's data.
const (
	// owned: the path names something of user A's. Anyone else is refused,
	// and an admin of the tenant is not.
	owned = "owned"
	// listed: a plain user's list leaves out what isn't theirs (marked
	// "SECRET" in the seed); the admin's has it.
	listed = "listed"
	// shared: everyone in the tenant sees it (marked "SHARED"), and never
	// anything marked "SECRET"; another tenant sees neither.
	shared = "shared"
	// phone: needs a running FreeSWITCH, so here only that nobody but the
	// owner gets as far as succeeding.
	phone = "phone"
	// open: returns nothing of anyone's, or only adds to the caller's tenant.
	open = "open"
)

type portalCase struct {
	kind, path, body string
	job              string // status of the seeded fax job; "" leaves it receiving
}

// portalCases says what each entry of portalRoutes does. A new entry has
// to be described here before the test passes. IDs are those of seedPortal.
var portalCases = map[string]portalCase{
	"GET /api/speed-dials":                                  {kind: shared, path: "/api/speed-dials"},
	"GET /api/queues":                                       {kind: shared, path: "/api/queues"},
	"GET /api/queues/:id/agents":                            {kind: shared, path: "/api/queues/1/agents"},
	"POST /api/queues/:id/agents/:agentId/pause":            {kind: owned, path: "/api/queues/1/agents/1/pause"},
	"POST /api/queues/:id/agents/:agentId/unpause":          {kind: owned, path: "/api/queues/1/agents/1/unpause"},
	"GET /api/conferences":                                  {kind: shared, path: "/api/conferences"},
	"POST /api/conferences":                                 {kind: open, path: "/api/conferences", body: `{"name":"New room","extension":"701"}`},
	"PUT /api/conferences/:id":                              {kind: owned, path: "/api/conferences/1", body: `{"name":"Renamed"}`},
	"DELETE /api/conferences/:id":                           {kind: owned, path: "/api/conferences/1"},
	"GET /api/conferences/live":                             {kind: phone, path: "/api/conferences/live"},
	"GET /api/conferences/:id/sessions":                     {kind: listed, path: "/api/conferences/1/sessions"},
	"GET /api/conferences/sessions/:sessionId/participants": {kind: owned, path: "/api/conferences/sessions/1/participants"},
	"GET /api/voicemail/boxes/:ext/messages":                {kind: owned, path: "/api/voicemail/boxes/1001/messages"},
	"GET /api/voicemail/messages/:id":                       {kind: owned, path: "/api/voicemail/messages/1"},
	"DELETE /api/voicemail/messages/:id":                    {kind: owned, path: "/api/voicemail/messages/1"},
	"POST /api/voicemail/messages/:id/read":                 {kind: owned, path: "/api/voicemail/messages/1/read"},
	"POST /api/voicemail/messages/:id/transcribe":           {kind: owned, path: "/api/voicemail/messages/1/transcribe"},
	"POST /api/voicemail/messages/:id/summarize":            {kind: owned, path: "/api/voicemail/messages/1/summarize"},
	"GET /api/voicemail/messages/:id/stream":                {kind: owned, path: "/api/voicemail/messages/1/stream"},
	"GET /api/recordings":                                   {kind: listed, path: "/api/recordings?kind=call"},
	"GET /api/recordings/:id":                               {kind: owned, path: "/api/recordings/1?kind=call"},
	"DELETE /api/recordings/:id":                            {kind: owned, path: "/api/recordings/1?kind=call"},
	"GET /api/recordings/:id/stream":                        {kind: owned, path: "/api/recordings/1/stream"},
	"GET /api/recordings/:id/download":                      {kind: owned, path: "/api/recordings/1/download"},
	"GET /api/recordings/:id/transcription":                 {kind: owned, path: "/api/recordings/1/transcription"},
	"POST /api/recordings/:id/transcribe":                   {kind: owned, path: "/api/recordings/1/transcribe"},
	"POST /api/recordings/:id/summarize":                    {kind: owned, path: "/api/recordings/1/summarize"},
	"POST /api/live/recording/start":                        {kind: phone, path: "/api/live/recording/start", body: `{"uuid":"11111111-1111-1111-1111-111111111111"}`},
	"POST /api/live/recording/stop":                         {kind: phone, path: "/api/live/recording/stop", body: `{"uuid":"11111111-1111-1111-1111-111111111111"}`},
	"POST /api/live/calls/:uuid/transcription":              {kind: phone, path: "/api/live/calls/11111111-1111-1111-1111-111111111111/transcription"},
	"DELETE /api/live/calls/:uuid/transcription":            {kind: phone, path: "/api/live/calls/11111111-1111-1111-1111-111111111111/transcription"},
	"GET /api/live/captions":                                {kind: phone, path: "/api/live/captions?uuid=11111111-1111-1111-1111-111111111111"},
	"POST /api/live/captions/start":                         {kind: phone, path: "/api/live/captions/start", body: `{"uuid":"11111111-1111-1111-1111-111111111111"}`},
	"POST /api/live/captions/stop":                          {kind: phone, path: "/api/live/captions/stop", body: `{"uuid":"11111111-1111-1111-1111-111111111111"}`},
	"GET /api/greetings/voices":                             {kind: open, path: "/api/greetings/voices"},
	"POST /api/devices/:mac/dial":                           {kind: phone, path: "/api/devices/AABBCCDDEEFF/dial", body: `{"number":"1002"}`},
	"POST /api/devices/:mac/transfer":                       {kind: phone, path: "/api/devices/AABBCCDDEEFF/transfer", body: `{"destination":"1002","type":"blind"}`},
	"GET /api/fax/jobs":                                     {kind: listed, path: "/api/fax/jobs"},
	"GET /api/fax/jobs/:jobId":                              {kind: owned, path: "/api/fax/jobs/1"},
	"DELETE /api/fax/jobs/:jobId":                           {kind: owned, path: "/api/fax/jobs/1"},
	"GET /api/fax/jobs/:jobId/download":                     {kind: owned, path: "/api/fax/jobs/1/download"},
	"POST /api/fax/jobs/:jobId/read":                        {kind: owned, path: "/api/fax/jobs/1/read", body: `{"read":true}`},
	"POST /api/fax/jobs/:jobId/retry":                       {kind: owned, path: "/api/fax/jobs/1/retry", job: "failed"},
	"POST /api/fax/send":                                    {kind: owned, path: "/api/fax/send", body: `{"prepared_id":"22222222-2222-2222-2222-222222222222","fax_box_id":1,"to":["5125550100"]}`},
	"POST /api/fax/prepare":                                 {kind: open, path: "/api/fax/prepare"},
	"GET /api/fax/prepared/:id/pages/:n":                    {kind: phone, path: "/api/fax/prepared/22222222-2222-2222-2222-222222222222/pages/1"},
	"POST /api/fax/jobs/:jobId/cancel":                      {kind: owned, path: "/api/fax/jobs/1/cancel", job: "queued"},
	"POST /api/fax/jobs/:jobId/forward":                     {kind: owned, path: "/api/fax/jobs/1/forward", body: `{"fax_box_id":1,"to":["5125550100"]}`},
	"GET /api/fax/boxes":                                    {kind: listed, path: "/api/fax/boxes"},
	"GET /api/fax/active":                                   {kind: listed, path: "/api/fax/active"},
	"GET /api/fax/stats":                                    {kind: listed, path: "/api/fax/stats"},
	"GET /api/tenant/modules":                               {kind: open, path: "/api/tenant/modules"},
	// Texting: 1001 is the only member of the seeded number.
	"GET /api/messaging/conversations":             {kind: listed, path: "/api/messaging/conversations"},
	"GET /api/messaging/conversations/:id":         {kind: owned, path: "/api/messaging/conversations/1"},
	"PUT /api/messaging/conversations/:id/assign":  {kind: owned, path: "/api/messaging/conversations/1/assign", body: `{"extension_id":11}`},
	"PUT /api/messaging/conversations/:id/status":  {kind: owned, path: "/api/messaging/conversations/1/status", body: `{"status":"resolved"}`},
	"POST /api/messaging/conversations/:id/unread": {kind: owned, path: "/api/messaging/conversations/1/unread", body: `{"message_id":1}`},
	"POST /api/messaging/send":                     {kind: owned, path: "/api/messaging/send", body: `{"thread_id":1,"body":"hello"}`},
	"GET /api/messaging/attachments/:id":           {kind: owned, path: "/api/messaging/attachments/1"},
	"GET /api/messaging/my-numbers":                {kind: listed, path: "/api/messaging/my-numbers"},
	"GET /api/messaging/replies":                   {kind: shared, path: "/api/messaging/replies"},
}

func seedPortal(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", uuid.NewString())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: logger.Discard})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&models.AuthSession{}, &models.Tenant{}, &models.TenantProfile{}, &models.ModuleState{}, &models.SettingValue{},
		&models.User{}, &models.Extension{}, &models.SpeedDialGroup{}, &models.RingGroup{}, &models.RingGroupDestination{},
		&models.Queue{}, &models.QueueAgent{}, &models.Conference{}, &models.ConferenceMember{}, &models.ConferenceSession{TotalJoins: 1},
		&models.ConferenceParticipant{}, &models.VoicemailBox{}, &models.VoicemailMessage{}, &models.CallRecording{},
		&models.Transcription{}, &models.Recording{}, &models.SpeechProfile{}, &models.AIJob{}, &models.Contact{},
		&models.FaxBox{}, &models.FaxJob{}, &models.FaxAttempt{}, &models.FaxPrepared{}, &models.FaxEndpoint{},
		&models.Device{}, &models.AuditLog{}, &models.Destination{}, &models.SMSNumberAssignment{}, &models.ChatThread{}, &models.ChatMessage{},
		&models.ChatAttachment{}, &models.ChatThreadRead{}, &models.MessageQueueItem{}, &models.MessagingProvider{}, &models.MessagingOptOut{},
		&models.MessagingSettings{}, &models.MessageEvent{}, &models.PermissionGroup{}, &models.TextReply{}); err != nil {
		t.Fatal(err)
	}
	must := func(v interface{}) {
		t.Helper()
		if err := db.Create(v).Error; err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(t.TempDir(), "SECRET.wav")
	if err := os.WriteFile(file, []byte("SECRET"), 0o600); err != nil {
		t.Fatal(err)
	}
	one, box := uint(1), uint(1)
	must(&models.ModuleState{Scope: models.ModuleScopeTenant, ScopeID: 1, Module: models.ModuleTranscription, Enabled: true})
	must(&models.Tenant{ID: 1, Name: "One", Domain: "one.test", Enabled: true})
	must(&models.Tenant{ID: 2, Name: "Two", Domain: "two.test", Enabled: true})
	must(&models.Extension{ID: 11, TenantID: 1, Extension: "1001", EffectiveCallerIDName: "SHARED", Password: "SECRET", VoicemailPassword: "SECRET", Enabled: true})
	must(&models.Extension{ID: 12, TenantID: 1, Extension: "1002", Enabled: true})
	// The same number in another tenant must not match A's things.
	must(&models.Extension{ID: 21, TenantID: 2, Extension: "1001", Enabled: true})
	must(&models.SpeedDialGroup{TenantID: 1, Name: "SHARED", Prefix: "*0", Entries: models.SpeedDialEntries{}})
	must(&models.RingGroup{TenantID: 1, Name: "SHARED", Extension: "500"})
	must(&models.Queue{ID: 1, TenantID: 1, Name: "SHARED", Extension: "600", Enabled: true})
	must(&models.QueueAgent{ID: 1, TenantID: 1, QueueID: 1, ExtensionID: 11, AgentName: "1001@one.test", Contact: "user/1001@one.test", Status: models.AgentStatus("SHARED")})
	must(&models.Conference{ID: 1, TenantID: 1, Name: "SHARED", Extension: "700", PIN: "SECRET1", ModeratorPIN: "SECRET2", OwnerExtensionID: ptr(uint(11))})
	must(&models.ConferenceSession{TotalJoins: 1, ID: 1, TenantID: 1, ConferenceID: 1, ConferenceName: "SECRET", StartTime: time.Now()})
	must(&models.ConferenceParticipant{TenantID: 1, SessionID: 1, CallerIDName: "SECRET", CallerIDNumber: "1001"})
	must(&models.VoicemailBox{ID: 1, TenantID: 1, Extension: "1001", ExtensionID: 11, Enabled: true})
	must(&models.VoicemailBox{ID: 2, TenantID: 2, Extension: "1001", ExtensionID: 21, Enabled: true})
	must(&models.VoicemailMessage{ID: 1, TenantID: 1, BoxID: 1, FilePath: file, CallerIDName: "SECRET", IsNew: true})
	must(&models.CallRecording{ID: 1, TenantID: 1, FileName: "SECRET.wav", FilePath: file, CalleeNumber: "1001", ExtensionID: ptr(uint(11))})
	must(&models.FaxBox{ID: 1, TenantID: 1, Name: "SECRET", DID: "5550001", Extension: "1001", Enabled: true})
	must(&models.FaxJob{ID: 1, TenantID: 1, FaxBoxID: &box, Direction: "inbound", CallerNumber: "SECRET", Status: "receiving"})
	must(&models.FaxPrepared{ID: 1, UUID: uuid.MustParse("22222222-2222-2222-2222-222222222222"), TenantID: 1, UserID: 99, Pages: 1, ExpiresAt: time.Now().Add(time.Hour)})
	must(&models.FaxEndpoint{TenantID: &one, Type: "tenant", TypeID: 1, EndpointType: models.FaxEndpointWebhook, Endpoint: "https://SECRET.test", Enabled: true})
	must(&models.Device{TenantID: 1, MAC: "AABBCCDDEEFF"})
	must(&models.User{ID: 5, TenantID: ptr(uint(1)), Username: "admin", Email: "admin@one.test", Password: "x", Role: models.RoleTenantAdmin, Enabled: true})
	// A shared texting number that only 1001 works.
	must(&models.Destination{ID: 1, TenantID: 1, DestinationNumber: "+15125550100", Description: "SECRET", SMSEnabled: true, SMSMode: "shared", Enabled: true})
	must(&models.SMSNumberAssignment{TenantID: 1, DestinationID: 1, ExtensionID: 11, Enabled: true})
	must(&models.ChatThread{ID: 1, TenantID: 1, Channel: models.ChannelSMS, LocalNumber: "+15125550100", RemoteNumber: "+15125559001", Status: "open"})
	must(&models.TextReply{TenantID: 1, Title: "SHARED", Body: "SHARED"})
	must(&models.ChatMessage{ID: 1, TenantID: 1, ThreadID: 1, SenderType: "contact", Body: "SECRET", Status: "delivered"})
	must(&models.ChatAttachment{ID: 1, TenantID: 1, MessageID: 1, FileName: "SECRET.jpg", ContentType: "image/jpeg", DataBase64: "U0VDUkVU"})
	return db
}

func ptr[T any](v T) *T { return &v }

// Every route open to plain users is called as a colleague of the owner
// and as the same extension number in another tenant.
func TestPortalRoutesKeepUsersApart(t *testing.T) {
	inList := map[string]bool{}
	for _, route := range portalRoutes {
		inList[route] = true
		if _, ok := portalCases[route]; !ok {
			t.Errorf("%s is open to plain users but has no case in portalCases: say what it must not show", route)
		}
	}
	cfg := &config.Config{JWTSecret: "test-secret-test-secret-test-secret", JWTExpiration: 1, InternalAPIKey: "x"}
	for route, tc := range portalCases {
		if !inList[route] {
			t.Errorf("%s has a case but isn't in portalRoutes", route)
			continue
		}
		t.Run(strings.ReplaceAll(route, "/", "_"), func(t *testing.T) {
			db := seedPortal(t)
			if tc.job != "" {
				db.Model(&models.FaxJob{}).Where("id = 1").Updates(map[string]interface{}{"direction": "outbound", "status": tc.job})
			}
			r := NewRouter(db, cfg)
			r.MsgManager.Stop()
			r.Init()
			token := func(ext *models.Extension) string {
				s, err := r.Auth.GenerateExtensionToken(ext)
				if err != nil {
					t.Fatal(err)
				}
				return s
			}
			owner := token(&models.Extension{ID: 11, TenantID: 1, Extension: "1001"})
			colleague := token(&models.Extension{ID: 12, TenantID: 1, Extension: "1002"})
			stranger := token(&models.Extension{ID: 21, TenantID: 2, Extension: "1001"})
			admin, err := r.Auth.GenerateToken(&models.User{ID: 5, TenantID: ptr(uint(1)), Role: models.RoleTenantAdmin})
			if err != nil {
				t.Fatal(err)
			}
			call := func(tok string) (int, string) {
				method, _, _ := strings.Cut(route, " ")
				req := httptest.NewRequest(method, tc.path, strings.NewReader(tc.body))
				req.Header.Set("Authorization", "Bearer "+tok)
				req.Header.Set("Content-Type", "application/json")
				resp, err := r.App.Test(req, -1)
				if err != nil {
					t.Fatal(err)
				}
				raw, _ := io.ReadAll(resp.Body)
				return resp.StatusCode, string(raw)
			}
			refused := func(st int) bool { return st == 403 || st == 404 }

			refusal := ""
			for who, tok := range map[string]string{"colleague": colleague, "stranger": stranger} {
				st, body := call(tok)
				if who == "colleague" {
					refusal = body
				}
				if strings.Contains(body, "SECRET") {
					t.Errorf("%s sees private data (%d): %s", who, st, body)
				}
				if who == "stranger" && strings.Contains(body, "SHARED") {
					t.Errorf("another tenant sees this tenant's data: %s", body)
				}
				switch tc.kind {
				case owned:
					// The stranger has a mailbox with this number of their own.
					ownBox := who == "stranger" && strings.Contains(tc.path, "/boxes/1001/") && strings.Contains(body, `"tenant_id":2`)
					if !refused(st) && !ownBox {
						t.Errorf("%s: got %d, want 403 or 404: %s", who, st, body)
					}
				case phone:
					if st < 400 {
						t.Errorf("%s: got %d: %s", who, st, body)
					}
				case shared, listed:
					if st != 200 && (who == "colleague" || st != 404) {
						t.Errorf("%s: got %d, want 200: %s", who, st, body)
					}
					if who == "colleague" && tc.kind == shared && !strings.Contains(body, "SHARED") {
						t.Errorf("colleague should see the tenant's list: %s", body)
					}
				}
			}

			// The refusals above mean something only if the route does work
			// for those who may use it.
			if tc.kind == owned || tc.kind == listed {
				// The seed has no real files or phone line, so some owner
				// requests still stop later on, but never with the refusal.
				if st, body := call(owner); body == refusal || (tc.kind == listed && st != 200) {
					t.Errorf("owner: got %d: %s", st, body)
				}
				if method, _, _ := strings.Cut(route, " "); method != "DELETE" && tc.kind == listed {
					st, body := call(admin)
					if st != 200 || (route != "GET /api/fax/stats" && !strings.Contains(body, "SECRET")) {
						t.Errorf("admin should see it: %d %s", st, body)
					}
				}
			}
			if route == "GET /api/fax/stats" {
				if _, body := call(colleague); strings.Contains(body, `"total_inbound":1`) {
					t.Errorf("colleague counts another's faxes: %s", body)
				}
			}
		})
	}
}

// These were open to plain users once and must stay admin-only.
func TestPortalClosedRoutes(t *testing.T) {
	r := NewRouter(seedPortal(t), &config.Config{JWTSecret: "test-secret-test-secret-test-secret", JWTExpiration: 1})
	r.MsgManager.Stop()
	r.Init()
	tok, _ := r.Auth.GenerateExtensionToken(&models.Extension{ID: 12, TenantID: 1, Extension: "1002"})
	for _, route := range []string{"POST /api/queues/1/agents", "DELETE /api/queues/1/agents/1", "GET /api/fax/endpoints", "GET /api/fax/endpoints?box_id=1"} {
		method, path, _ := strings.Cut(route, " ")
		req := httptest.NewRequest(method, path, strings.NewReader(`{"extension_id":12}`))
		req.Header.Set("Authorization", "Bearer "+tok)
		req.Header.Set("Content-Type", "application/json")
		resp, err := r.App.Test(req, -1)
		if err != nil {
			t.Fatal(err)
		}
		if resp.StatusCode != 403 {
			t.Errorf("%s: got %d, want 403", route, resp.StatusCode)
		}
	}
}
