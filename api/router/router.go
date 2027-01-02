package router

import (
	"callsign/config"
	"callsign/handlers"
	"callsign/handlers/freeswitch"
	"callsign/middleware"
	"callsign/models"
	"callsign/services/esl/modules/conference"
	"callsign/services/messaging"
	"callsign/services/trunks"
	"callsign/services/websocket"
	"callsign/services/xmlcache"
	"crypto/subtle"

	"github.com/gofiber/fiber/v2"
	log "github.com/sirupsen/logrus"
	"gorm.io/gorm"
)

// Router manages the Fiber application and routes
type Router struct {
	App               *fiber.App
	DB                *gorm.DB
	Config            *config.Config
	Auth              *middleware.AuthMiddleware
	Tenant            *middleware.TenantMiddleware
	Handler           *handlers.Handler
	FSHandler         *freeswitch.FSHandler
	ConferenceHandler *handlers.ConferenceHandler
	FaxHandler        *handlers.FaxHandler
	SMSNumberHandler  *handlers.SMSNumberHandler
	WebhookHandler    *handlers.WebhookHandler
	MsgManager        *messaging.Manager
	WSHub             *websocket.Hub
	// Changed tells the other servers of a system admin's change, when several
	// share the load.
	Changed func()
}

// NewRouter creates a new Router instance
func NewRouter(db *gorm.DB, cfg *config.Config) *Router {
	h := handlers.NewHandler(db, cfg)

	// Initialize WebSocket hub
	wsHub := websocket.NewHub()
	go wsHub.Run()

	// Initialize messaging manager
	msgManager := messaging.NewManager(db, cfg, wsHub)
	msgManager.Start()

	// Wire dependencies into handler
	h.SetWSHub(wsHub)
	h.SetMsgManager(msgManager)
	// Notifications start now, not on the first connection, so texting
	// inbox updates have somewhere to go.
	if h.NotificationManager == nil {
		h.NotificationManager = handlers.NewNotificationManager(cfg)
		h.NotificationManager.SetVerifier(h.Auth.VerifyToken)
		h.NotificationManager.SetAccess(h.Auth.AccessOf)
		h.NotificationManager.SetExtension(h.ExtensionOf)
		go h.NotificationManager.Run()
	}
	msgManager.Inbox = h.NotificationManager

	// Create FreeSWITCH XML handler and share its cache with the main handler.
	// When handlers modify config (extensions, routes, ACLs, etc.), they call
	// flushXMLCache() which invalidates this cache. The next mod_xml_curl
	// request from FreeSWITCH then gets fresh data from the database.
	fsHandler := freeswitch.NewFSHandler(db, cfg)
	h.SetXMLCache(fsHandler.Cache)
	h.Trunks = trunks.New(db, h.SwitchCommand, fsHandler.Cache.Flush)
	fsHandler.Trunks = h.Trunks
	models.FlushDirectory = func(domain string, users []string) {
		for _, u := range users {
			fsHandler.Cache.Delete(xmlcache.DirectoryKey(domain, u))
		}
	}

	return &Router{
		// 25 MB: fax documents can be 20 MB (render.MaxUploadBytes).
		App:               fiber.New(fiber.Config{BodyLimit: 25 << 20}),
		DB:                db,
		Config:            cfg,
		Auth:              h.Auth, // one instance: its limiter and session cache are shared
		Tenant:            middleware.NewTenantMiddleware(db),
		Handler:           h,
		FSHandler:         fsHandler,
		ConferenceHandler: handlers.NewConferenceHandler(db, nil),
		FaxHandler:        handlers.NewFaxHandler(h),
		SMSNumberHandler:  handlers.NewSMSNumberHandler(db),
		WebhookHandler:    handlers.NewWebhookHandler(msgManager),
		MsgManager:        msgManager,
		WSHub:             wsHub,
	}
}

// internalKeyAuth validates the X-Internal-Key header for internal service access
func (r *Router) internalKeyAuth() fiber.Handler {
	return func(c *fiber.Ctx) error {
		key := c.Get("X-Internal-Key")
		configuredKey := r.Config.InternalAPIKey // required at startup (config.Validate)

		if key == "" || configuredKey == "" || subtle.ConstantTimeCompare([]byte(key), []byte(configuredKey)) != 1 {
			return c.Status(fiber.StatusUnauthorized).JSON(fiber.Map{"error": "Invalid or missing internal API key"})
		}

		return c.Next()
	}
}

// SetConferenceService wires the conference service into the ConferenceHandler after startup
func (r *Router) SetConferenceService(svc *conference.Service) {
	r.ConferenceHandler.Service = svc
}

// portalRoutes are the tenant routes a plain user (role "user", including an
// extension login) may call: what the phone portal and web client use. Each
// entry is "METHOD /api/path" as registered. Handlers on these routes that
// return per-extension data must still check ownership themselves, and
// each entry needs a case in portal_access_test.go.
var portalRoutes = []string{
	"GET /api/speed-dials",
	"GET /api/queues",
	"GET /api/queues/:id/agents",
	"POST /api/queues/:id/agents/:agentId/pause",
	"POST /api/queues/:id/agents/:agentId/unpause",
	"GET /api/conferences",
	"POST /api/conferences",
	"PUT /api/conferences/:id",
	"DELETE /api/conferences/:id",
	"GET /api/conferences/live",
	"GET /api/conferences/:id/sessions",
	"GET /api/conferences/sessions/:sessionId/participants",
	"GET /api/voicemail/boxes/:ext/messages",
	"GET /api/voicemail/messages/:id",
	"DELETE /api/voicemail/messages/:id",
	"POST /api/voicemail/messages/:id/read",
	"POST /api/voicemail/messages/:id/summarize",
	"POST /api/voicemail/messages/:id/transcribe",
	"GET /api/voicemail/messages/:id/stream",
	"GET /api/recordings",
	"GET /api/recordings/:id",
	"DELETE /api/recordings/:id",
	"GET /api/recordings/:id/stream",
	"GET /api/recordings/:id/download",
	"GET /api/recordings/:id/transcription",
	"POST /api/recordings/:id/summarize",
	"POST /api/recordings/:id/transcribe",
	"POST /api/live/recording/start",
	"POST /api/live/recording/stop",
	"POST /api/live/calls/:uuid/transcription",
	"DELETE /api/live/calls/:uuid/transcription",
	"GET /api/live/captions",
	"POST /api/live/captions/start",
	"POST /api/live/captions/stop",
	"GET /api/greetings/voices",
	"POST /api/devices/:mac/dial",
	"POST /api/devices/:mac/transfer",
	"GET /api/fax/jobs",
	"GET /api/fax/jobs/:jobId",
	"DELETE /api/fax/jobs/:jobId",
	"GET /api/fax/jobs/:jobId/download",
	"POST /api/fax/jobs/:jobId/read",
	"POST /api/fax/jobs/:jobId/retry",
	"POST /api/fax/send",
	"POST /api/fax/prepare",
	"GET /api/fax/prepared/:id/pages/:n",
	"POST /api/fax/jobs/:jobId/cancel",
	"POST /api/fax/jobs/:jobId/forward",
	"GET /api/fax/boxes",
	"GET /api/fax/active",
	"GET /api/fax/stats",
	"GET /api/tenant/modules",
	// Texting: members see only their numbers' conversations
	// (services/messaging/audience.go); every handler checks.
	"GET /api/messaging/conversations",
	"GET /api/messaging/conversations/:id",
	"PUT /api/messaging/conversations/:id/assign",
	"PUT /api/messaging/conversations/:id/status",
	"POST /api/messaging/conversations/:id/unread",
	"POST /api/messaging/send",
	"GET /api/messaging/attachments/:id",
	"GET /api/messaging/my-numbers",
	"GET /api/messaging/replies",
}

// Init sets up all routes and middleware
func (r *Router) Init() {
	// Global middleware
	r.App.Use(middleware.Recovery())
	r.App.Use(middleware.ClientAddress())
	r.App.Use(middleware.RequestLogger())
	r.App.Use(middleware.CORS(r.Config))

	// API base group
	api := r.App.Group("/api")

	// Health check (public)
	api.Get("/health", r.Handler.Health)
	// The web proxy asks before it gets a certificate for a domain
	api.Get("/tls/allowed", r.Handler.CertificateAllowed)
	// Decline on a call notification, with the app closed
	api.Post("/push/decline/:id", r.Handler.DeclineWake)

	// Public authentication routes
	auth := api.Group("/auth")
	auth.Post("/login", r.Handler.Login)
	auth.Post("/admin/login", r.Handler.AdminLogin)
	auth.Post("/extension/login", r.Handler.ExtensionLogin)
	// No public /auth/register: it created tenantless accounts and nothing in
	// the UI used it. Admins create users through /api/users.
	auth.Get("/password/reset", r.Handler.PasswordResetOptions)
	auth.Post("/password/reset", r.Handler.RequestPasswordReset)
	auth.Post("/password/reset/confirm", r.Handler.ConfirmPasswordReset)
	// Refresh checks its own token: it may have expired while its session
	// lives.
	auth.Post("/refresh", r.Handler.RefreshToken)
	// The second step of signing in: the challenge is the credential.
	auth.Post("/mfa/verify", r.Handler.VerifyMFA)
	// Single sign-on: the browser goes to the provider and back; the page
	// then trades a one-time code for the session.
	auth.Get("/sso/options", r.Handler.SSOOptions)
	auth.Get("/sso/callback", r.Handler.SSOCallback)
	auth.Get("/sso/:id/start", r.Handler.StartSSO)
	auth.Post("/sso/exchange", r.Handler.ExchangeSSO)

	// Public WebSocket routes (auth handled inside handler via first message)
	api.Get("/system/console", r.Handler.FreeSwitchConsole)
	api.Get("/ws/notifications", r.Handler.NotificationWebSocket)
	// FreeSWITCH streams a call's audio here (live transcription); the
	// one-time token in the path is the credential.
	api.Get("/live-media/:token", r.Handler.LiveMediaSocket)

	// Device provisioning (public, authenticated via tenant secret in URL)
	// URL format: /provision/{tenant_uuid}/{secret}/{mac}.cfg
	// Fax documents by a webhook's signed, expiring link (no login)
	api.Get("/fax/documents/:token", r.FaxHandler.FaxDocument)
	// A text's attachment for the carrier sending it, by a signed,
	// expiring link (no login)
	api.Get("/media/m/:token", r.Handler.PublicMedia)
	// System backup downloads, by a signed link that expires (no sign-in)
	api.Get("/backups/download/:token", r.Handler.DownloadBackup)
	api.Get("/tenant-exports/download/:token", r.Handler.DownloadTenantExport)

	// Firmware files, for phones: the random UUID is the credential
	api.Get("/firmware/:uuid/*", r.Handler.DownloadFirmware)

	provision := api.Group("/provision")
	provision.Get("/:tenant/:secret/:mac", r.Handler.GetDeviceConfigSecure)

	// Public API (/api/v1), for other systems: API keys only, never a
	// portal login, so keys can't reach the portal's routes.
	v1 := newGroup(api).Group("/v1")
	v1.Get("/openapi.json", r.Handler.V1OpenAPI)
	keyed := v1.Group("", middleware.RequireAPIKey(r.DB, middleware.NewRateLimiter(10, 50)), r.home,
		middleware.AuditMiddleware(r.DB), middleware.Idempotent(r.DB))
	faxV1 := keyed.Group("", r.Handler.V1RequireModule(models.ModuleFax))
	faxV1.Get("/fax-boxes", middleware.RequireScope("faxes:read", "faxes:send"), r.FaxHandler.V1ListFaxBoxes)
	faxV1.Get("/faxes", middleware.RequireScope("faxes:read"), r.FaxHandler.V1ListFaxes)
	faxV1.Post("/faxes", middleware.RequireScope("faxes:send"), r.FaxHandler.V1SendFax)
	faxV1.Get("/faxes/:id", middleware.RequireScope("faxes:read"), r.FaxHandler.V1GetFax)
	faxV1.Get("/faxes/:id/document", middleware.RequireScope("faxes:read"), r.FaxHandler.V1FaxDocument)
	faxV1.Post("/faxes/:id/cancel", middleware.RequireScope("faxes:send"), r.FaxHandler.V1CancelFax)
	vmV1 := keyed.Group("", r.Handler.V1RequireModule(models.ModuleVoicemail))
	vmV1.Get("/voicemails/:id/audio", middleware.RequireScope("voicemail:read"), r.Handler.V1VoicemailAudio)
	vmV1.Get("/voicemails/:id/transcript", middleware.RequireScope("voicemail:read"), r.Handler.V1VoicemailTranscript)
	vmV1.Post("/voicemails/:id/summarize", r.Handler.V1RequireModule(models.ModuleTranscription),
		middleware.RequireScope("transcripts:write"), r.Handler.V1SummarizeVoicemail)
	vmV1.Post("/voicemails/:id/transcribe", r.Handler.V1RequireModule(models.ModuleTranscription),
		middleware.RequireScope("transcripts:write"), r.Handler.V1TranscribeVoicemail)
	keyed.Get("/extensions", middleware.RequireScope("extensions:read"), r.Handler.V1ListExtensions)
	keyed.Get("/extensions/:ext", middleware.RequireScope("extensions:read"), r.Handler.V1GetExtension)
	keyed.Patch("/extensions/:ext", middleware.RequireScope("extensions:rename"), r.Handler.V1RenameExtension)
	keyed.Post("/extensions/:ext/reset", r.Handler.V1ResetExtension) // checks the scopes its options need
	keyed.Get("/events", middleware.RequireScope("events:read"), r.Handler.V1ListEvents)
	keyed.Get("/events/stream", middleware.RequireScope("events:read"), r.Handler.V1StreamEvents)
	keyed.Get("/voicemail/:mailbox", middleware.RequireScope("voicemail:manage"), r.Handler.V1GetMailbox)
	keyed.Delete("/voicemail/:mailbox/messages", middleware.RequireScope("voicemail:manage"), r.Handler.V1ClearMailbox)
	keyed.Put("/voicemail/:mailbox/pin", middleware.RequireScope("voicemail:manage"), r.Handler.V1SetMailboxPIN)
	keyed.Delete("/voicemail/:mailbox/greeting", middleware.RequireScope("voicemail:manage"), r.Handler.V1ResetGreeting)
	keyed.Post("/calls", middleware.RequireScope("calls:originate"), r.Handler.V1PlaceCall)
	keyed.Get("/calls/:id", middleware.RequireScope("calls:originate"), r.Handler.V1GetCall)
	keyed.Post("/calls/:id/record", middleware.RequireScope("calls:record"), r.Handler.V1StartRecording)
	keyed.Delete("/calls/:id/record", middleware.RequireScope("calls:record"), r.Handler.V1StopRecording)
	schedV1 := keyed.Group("/extensions/:ext/scheduled-calls", r.Handler.V1RequireModule(models.ModuleScheduledCalls))
	schedV1.Get("/", middleware.RequireScope("schedules:read", "schedules:write"), r.Handler.V1ListScheduledCalls)
	schedV1.Post("/", middleware.RequireScope("schedules:write"), r.Handler.V1CreateScheduledCall)
	schedV1.Get("/:id", middleware.RequireScope("schedules:read", "schedules:write"), r.Handler.V1GetScheduledCall)
	schedV1.Delete("/:id", middleware.RequireScope("schedules:write"), r.Handler.V1CancelScheduledCall)
	recV1 := keyed.Group("", r.Handler.V1RequireModule(models.ModuleRecording))
	recV1.Get("/recordings/:id/audio", middleware.RequireScope("recordings:read"), r.Handler.V1RecordingAudio)
	recV1.Get("/recordings/:id/transcript", middleware.RequireScope("recordings:read"), r.Handler.V1RecordingTranscript)
	recV1.Post("/recordings/:id/summarize", r.Handler.V1RequireModule(models.ModuleTranscription),
		middleware.RequireScope("transcripts:write"), r.Handler.V1SummarizeRecording)
	recV1.Post("/recordings/:id/transcribe", r.Handler.V1RequireModule(models.ModuleTranscription),
		middleware.RequireScope("transcripts:write"), r.Handler.V1TranscribeRecording)
	texting := r.Handler.V1RequireTexting // per route: a group's middleware would reach later routes too
	textingOn := r.Handler.V1RequireModule(models.ModuleTexting)
	keyed.Get("/threads", texting, textingOn, middleware.RequireScope("messages:read"), r.Handler.V1ListThreads)
	keyed.Get("/threads/:id", texting, textingOn, middleware.RequireScope("messages:read"), r.Handler.V1GetThread)
	keyed.Patch("/threads/:id", texting, textingOn, middleware.RequireScope("messages:send"), r.Handler.V1UpdateThread)
	keyed.Get("/threads/:id/messages", texting, textingOn, middleware.RequireScope("messages:read"), r.Handler.V1ListThreadMessages)
	keyed.Get("/threads/:id/attachments/:attachmentId", texting, textingOn, middleware.RequireScope("messages:read"), r.Handler.V1ThreadAttachment)
	keyed.Post("/messages", texting, textingOn, middleware.RequireScope("messages:send"), r.Handler.V1SendText)
	api.All("/v1/*", r.Handler.V1NotFound)

	// Internal routes (authenticated via X-Internal-Key header)
	// These are for internal services like fail2ban
	internal := api.Group("/internal")
	internal.Use(r.internalKeyAuth())
	internal.Post("/fail2ban/report", r.Handler.ReportBannedIP)

	// FreeSWITCH XML CURL endpoints — MUST be registered before protected
	// middleware so that RequireAuth() (JWT) does not intercept them.
	// FreeSWITCH authenticates via its own Basic Auth middleware.
	fs := r.App.Group("/api/freeswitch")
	fs.Use(freeswitch.FreeSwitchAuthMiddleware(r.Config))
	// Individual section handlers - FreeSWITCH mod_xml_curl calls these
	fs.Post("/directory", r.FSHandler.HandleXMLCurl)     // sip_auth, registration
	fs.Post("/dialplan", r.FSHandler.HandleXMLCurl)      // call routing
	fs.Post("/configuration", r.FSHandler.HandleXMLCurl) // sofia, event_socket, etc

	// Legacy combined handler (for backwards compatibility)
	fs.Post("/xmlapi", r.FSHandler.HandleXMLCurl)

	// CDR handler - receives POST from mod_xml_cdr
	// Config in FreeSWITCH: <param name="url" value="http://127.0.0.1:8080/api/freeswitch/cdr"/>
	fs.Post("/cdr", r.FSHandler.HandleXMLCDR)

	// Cache management endpoints
	fs.Get("/cache/flush", r.FSHandler.FlushCache)
	fs.Get("/cache/stats", r.FSHandler.CacheStats)

	// Protected routes (require authentication)
	protected := newGroup(api)
	protected.Use(r.Auth.RequireAuth())
	protected.Use(middleware.AuditMiddleware(r.DB))

	protected.Get("/locale", r.Tenant.RequireTenant(), r.Handler.GetLocale)

	// Auth routes (authenticated)
	protectedAuth := protected.Group("/auth")
	protectedAuth.Get("/me", r.Handler.GetProfile)
	protectedAuth.Put("/password", r.Handler.ChangePassword)
	protectedAuth.Post("/logout", r.Handler.Logout)
	protectedAuth.Get("/sessions", r.Handler.ListMySessions)
	protectedAuth.Delete("/sessions/:id", r.Handler.EndMySession)
	protectedAuth.Post("/sessions/end-others", r.Handler.EndMyOtherSessions)
	protectedAuth.Get("/mfa", r.Handler.GetMyMFA)
	protectedAuth.Post("/mfa/totp", r.Handler.StartTOTP)
	protectedAuth.Post("/mfa/totp/:id/confirm", r.Handler.ConfirmTOTP)
	protectedAuth.Post("/mfa/recovery-codes", r.Handler.NewMyRecoveryCodes)
	protectedAuth.Post("/mfa/off", r.Handler.TurnOffMyMFA)

	// Tenant-scoped routes
	// Tenant admins (and system admins scoped to a tenant) can use every
	// route here. Plain users, including extension logins, can use only the
	// routes the phone portal needs (portalRoutes); anything added here is
	// admin-only unless it is listed there.
	tenantScoped := protected.Group("")
	tenantScoped.Use(r.Tenant.RequireTenant(), r.home)
	tenantScoped.Use(r.Auth.RequireTenantAdminExcept(portalRoutes))
	// Admins with a permission group: only their areas (admin_areas.go)
	tenantScoped.Use(r.Auth.LimitAdmins(adminRule, portalRoutes))

	// Tenant Settings
	tenant := tenantScoped.Group("/tenant")
	tenant.Get("/settings", r.Handler.GetTenantSettings)
	tenant.Put("/settings", r.Handler.UpdateTenantSettings)
	tenant.Post("/provisioning-secret", r.Handler.RegenerateProvisioningSecret)
	tenant.Get("/sign-in-policy", r.Handler.GetSignInPolicy)
	tenant.Put("/sign-in-policy", r.Handler.UpdateSignInPolicy)
	tenant.Get("/sso-providers", r.Handler.ListIdentityProviders)
	tenant.Post("/sso-providers", r.Handler.CreateIdentityProvider)
	tenant.Put("/sso-providers/:id", r.Handler.UpdateIdentityProvider)
	tenant.Delete("/sso-providers/:id", r.Handler.DeleteIdentityProvider)
	tenant.Get("/branding", r.Handler.GetTenantBranding)
	tenant.Put("/branding", r.Handler.UpdateTenantBranding)
	tenant.Get("/smtp", r.Handler.GetTenantSMTP)
	tenant.Put("/smtp", r.Handler.UpdateTenantSMTP)
	tenant.Post("/smtp/test", r.Handler.TestTenantSMTP)
	tenant.Get("/email-templates", r.Handler.ListEmailTemplates)
	tenant.Put("/email-templates/:kind", r.Handler.UpdateEmailTemplate)
	tenant.Delete("/email-templates/:kind", r.Handler.ResetEmailTemplate)
	tenant.Post("/email-templates/:kind/test", r.Handler.TestEmailTemplate)
	tenant.Get("/messaging", r.Handler.GetTenantMessaging)
	tenant.Put("/messaging", r.Handler.UpdateTenantMessaging)

	// Capability modules (voicemail, ...): resolved state and tenant overrides
	tenant.Get("/api-keys", r.Handler.ListAPIKeys)
	tenant.Post("/api-keys", r.Handler.CreateAPIKey)
	tenant.Put("/api-keys/:id", r.Handler.UpdateAPIKey)
	tenant.Delete("/api-keys/:id", r.Handler.RevokeAPIKey)

	// Integrations: connectors, event subscriptions, delivery log
	tenant.Get("/integrations/connectors", r.Handler.ListConnectors)
	tenant.Post("/integrations/connectors", r.Handler.CreateConnector)
	tenant.Put("/integrations/connectors/:id", r.Handler.UpdateConnector)
	tenant.Delete("/integrations/connectors/:id", r.Handler.DeleteConnector)
	tenant.Post("/integrations/connectors/:id/test", r.Handler.TestConnector)
	tenant.Post("/integrations/connectors/:id/rotate-secret", r.Handler.RotateConnectorSecret)
	tenant.Get("/integrations/subscriptions", r.Handler.ListSubscriptions)
	tenant.Post("/integrations/subscriptions", r.Handler.CreateSubscription)
	tenant.Put("/integrations/subscriptions/:id", r.Handler.UpdateSubscription)
	tenant.Delete("/integrations/subscriptions/:id", r.Handler.DeleteSubscription)
	tenant.Post("/integrations/subscriptions/:id/redeliver-dead", r.Handler.RedeliverDead)
	tenant.Get("/integrations/deliveries", r.Handler.ListDeliveries)
	tenant.Get("/integrations/deliveries/:id", r.Handler.GetDelivery)
	tenant.Post("/integrations/deliveries/:id/redeliver", r.Handler.RedeliverDelivery)

	tenant.Get("/modules", r.Handler.ListTenantModules)
	tenant.Put("/modules/:key", r.Handler.SetTenantModule)

	// Inherited settings: the tenant's values over its plan's and the
	// system's, and an extension's view of them
	// Setup checklist for the tenant admin's overview
	tenant.Get("/setup-checklist", r.Handler.GetSetupChecklist)
	tenant.Get("/settings/values", r.Handler.GetTenantSettingValues)
	tenant.Get("/ai-usage", r.Handler.GetTenantAIUsage)
	// The tenant's own AI providers (bring your own key).
	// Voices don't need the transcription module; transcribing does.
	ownSpeech := tenant.Group("/speech-profiles")
	ownSpeech.Get("/", r.Handler.ListTenantSpeechProfiles)
	ownSpeech.Post("/", r.Handler.CreateTenantSpeechProfile)
	ownSpeech.Delete("/default", r.Handler.UseSystemSpeechProfile)
	ownSpeech.Put("/:id", r.Handler.UpdateTenantSpeechProfile)
	ownSpeech.Delete("/:id", r.Handler.DeleteTenantSpeechProfile)
	ownSpeech.Post("/:id/default", r.Handler.UseTenantSpeechProfile)
	ownSpeech.Post("/:id/test", r.Handler.TestTenantSpeechProfile)
	ownSpeech.Get("/:id/voices", r.Handler.TenantSpeechProfileVoices)
	ownSpeech.Post("/:id/speak", r.Handler.SpeakTenantSpeechProfile)
	ownModels := tenant.Group("/llm-profiles", r.Handler.RequireModule(models.ModuleTranscription))
	ownModels.Get("/", r.Handler.ListTenantLLMProfiles)
	ownModels.Post("/", r.Handler.CreateTenantLLMProfile)
	ownModels.Delete("/default", r.Handler.UseSystemLLMProfile)
	ownModels.Put("/:id", r.Handler.UpdateTenantLLMProfile)
	ownModels.Delete("/:id", r.Handler.DeleteTenantLLMProfile)
	ownModels.Post("/:id/default", r.Handler.UseTenantLLMProfile)
	ownModels.Post("/:id/test", r.Handler.TestTenantLLMProfile)
	summaryTemplates := tenant.Group("/summary-templates", r.Handler.RequireModule(models.ModuleTranscription))
	summaryTemplates.Get("/", r.Handler.ListTenantSummaryTemplates)
	summaryTemplates.Put("/:kind", r.Handler.SaveTenantSummaryTemplate)
	summaryTemplates.Delete("/:kind", r.Handler.ResetTenantSummaryTemplate)
	summaryTemplates.Post("/:kind/preview", r.Handler.PreviewTenantSummaryTemplate)
	tenant.Put("/settings/values/:module/:key", r.Handler.SetTenantSettingValue)
	tenant.Get("/settings/extension", r.Handler.GetExtensionInheritedSettings)

	// Who is told about emergency calls, and the calls
	tenant.Get("/emergency-alerts", r.Handler.GetEmergencyAlerts)
	tenant.Put("/emergency-alerts", r.Handler.UpdateEmergencyAlerts)
	tenant.Post("/emergency-alerts/test", r.Handler.TestEmergencyAlerts)
	tenant.Get("/emergency-calls", r.Handler.ListEmergencyCalls)
	tenant.Get("/emergency-routing", r.Handler.GetEmergencyRouting)

	// Offices
	tenant.Get("/sites", r.Handler.ListSites)
	tenant.Post("/sites", r.Handler.SaveSite)
	tenant.Get("/sites/:id", r.Handler.GetSite)
	tenant.Put("/sites/:id", r.Handler.SaveSite)
	tenant.Delete("/sites/:id", r.Handler.DeleteSite)

	// E911 Locations
	tenant.Get("/locations", r.Handler.ListLocations)
	tenant.Post("/locations", r.Handler.CreateLocation)
	tenant.Get("/locations/:id", r.Handler.GetLocation)
	tenant.Put("/locations/:id", r.Handler.UpdateLocation)
	tenant.Delete("/locations/:id", r.Handler.DeleteLocation)

	// Extensions
	// Plan usage: each limited resource with its count and the plan's limit
	tenantScoped.Get("/usage", r.Handler.GetTenantUsage)
	// The bell: what went wrong lately, in the areas the admin may see
	tenantScoped.Get("/bell", r.Handler.GetBell)
	tenantScoped.Put("/bell/seen", r.Handler.SeeBell)
	tenantScoped.Get("/dial-codes/check", r.Handler.CheckNumber)
	tenantScoped.Get("/call-handling/choices", r.Handler.GetCallHandlingChoices)
	tenantScoped.Get("/destinations", r.Handler.GetDestinations)
	tenantScoped.Get("/destinations/usage", r.Handler.GetDestinationUsage)
	tenantScoped.Get("/call-map", r.Handler.GetCallMap)

	extensions := tenantScoped.Group("/extensions")
	extensions.Get("/", r.Handler.ListExtensions)
	extensions.Post("/", r.Handler.CreateExtension)
	extensions.Get("/status", r.Handler.ListExtensionStatus)
	extensions.Post("/import/check", r.Handler.CheckExtensionImport)
	extensions.Post("/import", r.Handler.ImportExtensions)
	extensions.Get("/:ext", r.Handler.GetExtension)
	extensions.Put("/:ext", r.Handler.UpdateExtension)
	extensions.Delete("/:ext", r.Handler.DeleteExtension)
	extensions.Post("/:ext/mfa/reset", r.Handler.ResetExtensionMFA)
	extensions.Get("/:ext/status", r.Handler.GetExtensionStatus)
	extensions.Get("/:ext/endpoints", r.Handler.GetExtensionEndpoints)
	extensions.Post("/:ext/device-lines", r.Handler.AddExtensionToDevice)
	extensions.Put("/:ext/device-lines/:lineId", r.Handler.UpdateExtensionLine)
	extensions.Put("/:ext/device-configs", r.Handler.UpdateExtensionDeviceConfigs)
	extensions.Delete("/:ext/device-lines/:lineId", r.Handler.RemoveExtensionFromDevice)

	// Call Handling Rules for Extension
	extensions.Get("/:ext/call-handling", r.Handler.GetCallHandling)
	extensions.Post("/:ext/call-handling/try", r.Handler.TryCallHandling)
	extensions.Get("/:ext/call-rules", r.Handler.ListCallHandlingRules)
	extensions.Post("/:ext/call-rules", r.Handler.CreateCallHandlingRule)
	extensions.Put("/:ext/call-rules/:ruleId", r.Handler.UpdateCallHandlingRule)
	extensions.Delete("/:ext/call-rules/:ruleId", r.Handler.DeleteCallHandlingRule)
	extensions.Post("/:ext/call-rules/reorder", r.Handler.ReorderCallHandlingRules)

	tenantScoped.Get("/classes-of-service", r.Handler.ListClassesOfService)

	// Extension Profiles
	extProfiles := tenantScoped.Group("/extension-profiles")
	extProfiles.Get("/", r.Handler.ListExtensionProfiles)
	extProfiles.Post("/", r.Handler.CreateExtensionProfile)
	extProfiles.Get("/:id", r.Handler.GetExtensionProfile)
	extProfiles.Get("/:id/settings", r.Handler.GetExtensionProfileSettings)
	extProfiles.Put("/:id", r.Handler.UpdateExtensionProfile)
	extProfiles.Delete("/:id", r.Handler.DeleteExtensionProfile)

	// Call Handling Rules for Profile
	extProfiles.Post("/:id/duplicate", r.Handler.DuplicateExtensionProfile)
	extProfiles.Get("/:id/call-rules", r.Handler.ListProfileCallHandlingRules)
	extProfiles.Post("/:id/call-rules", r.Handler.CreateProfileCallHandlingRule)
	extProfiles.Put("/:id/call-rules/:ruleId", r.Handler.UpdateProfileCallHandlingRule)
	extProfiles.Delete("/:id/call-rules/:ruleId", r.Handler.DeleteProfileCallHandlingRule)
	extProfiles.Post("/:id/call-rules/reorder", r.Handler.ReorderProfileCallHandlingRules)

	// Devices
	devices := tenantScoped.Group("/devices")
	devices.Get("/", r.Handler.ListDevices)
	// Which phones are signed in (before /:id, which would take "status")
	devices.Get("/status", r.Handler.ListDeviceStatus)
	devices.Post("/", r.Handler.CreateDevice)
	devices.Post("/preview", r.Handler.PreviewDevice)
	devices.Get("/:id", r.Handler.GetDevice)
	devices.Put("/:id", r.Handler.UpdateDevice)
	devices.Delete("/:id", r.Handler.DeleteDevice)
	devices.Post("/:id/assign-user", r.Handler.AssignDeviceToUser)
	devices.Post("/:id/assign-profile", r.Handler.AssignDeviceToProfile)
	devices.Post("/:id/reprovision", r.Handler.ReprovisionDevice)
	devices.Post("/:id/reboot", r.Handler.RebootDevice)
	devices.Put("/:id/lines", r.Handler.UpdateDeviceLines)

	// What's signed in now, and signing it out
	tenantScoped.Get("/signed-in", r.Handler.ListSignedIn)
	tenantScoped.Post("/signed-in/sign-out", r.Handler.SignOutPhone)

	// Client Registrations (apps, web clients, device registrations)
	registrations := tenantScoped.Group("/registrations")
	registrations.Get("/", r.Handler.ListClientRegistrations)
	registrations.Post("/provision", r.Handler.ProvisionClientRegistration)
	registrations.Delete("/:id", r.Handler.DeleteClientRegistration)
	registrations.Get("/unassigned", r.Handler.ListUnassignedRegistrations)
	registrations.Post("/:id/assign", r.Handler.AssignRegistration)
	registrations.Get("/extension/:id", r.Handler.ListExtensionRegistrations)

	// Device Profiles (tenant-level device grouping)
	deviceProfiles := tenantScoped.Group("/device-profiles")
	deviceProfiles.Get("/", r.Handler.ListDeviceProfiles)
	deviceProfiles.Post("/", r.Handler.CreateDeviceProfile)
	deviceProfiles.Get("/:id", r.Handler.GetDeviceProfile)
	deviceProfiles.Put("/:id", r.Handler.UpdateDeviceProfile)
	deviceProfiles.Delete("/:id", r.Handler.DeleteDeviceProfile)

	// Device Templates (tenant-level, includes system templates)
	deviceTemplates := tenantScoped.Group("/device-templates")
	deviceTemplates.Get("/", r.Handler.ListDeviceTemplates)
	deviceTemplates.Post("/", r.Handler.CreateDeviceTemplate)
	deviceTemplates.Get("/:id", r.Handler.GetDeviceTemplate)
	deviceTemplates.Put("/:id", r.Handler.UpdateDeviceTemplate)
	deviceTemplates.Delete("/:id", r.Handler.DeleteDeviceTemplate)
	deviceTemplates.Get("/:id/diff", r.Handler.DiffDeviceTemplate)
	deviceTemplates.Get("/:id/export", r.Handler.ExportDeviceTemplate)

	// Voicemail
	voicemail := tenantScoped.Group("/voicemail", r.Handler.RequireModule(models.ModuleVoicemail))
	voicemail.Get("/boxes", r.Handler.ListVoicemailBoxes)
	voicemail.Post("/boxes", r.Handler.CreateVoicemailBox)
	voicemail.Get("/boxes/:ext", r.Handler.GetVoicemailBox)
	voicemail.Put("/boxes/:ext", r.Handler.UpdateVoicemailBox)
	voicemail.Delete("/boxes/:ext", r.Handler.DeleteVoicemailBox)
	// What callers hear before the beep, when it isn't the standard greeting
	voicemail.Get("/boxes/:ext/greeting", r.Handler.StreamMailboxGreeting)
	voicemail.Post("/boxes/:ext/greeting", r.Handler.UploadMailboxGreeting)
	voicemail.Delete("/boxes/:ext/greeting", r.Handler.ResetMailboxGreeting)
	// Who is told about a new message, and how it went
	voicemail.Get("/boxes/:ext/on-call", r.Handler.GetOnCallList)
	voicemail.Put("/boxes/:ext/on-call", r.Handler.UpdateOnCallList)
	voicemail.Get("/on-call/alerts", r.Handler.ListOnCallAlerts)
	voicemail.Post("/on-call/alerts/:id/stop", r.Handler.StopOnCallAlert)
	// How the emails about messages went
	voicemail.Get("/emails", r.Handler.ListVoicemailEmails)
	voicemail.Post("/emails/:id/retry", r.Handler.RetryVoicemailEmail)
	// Voicemail messages
	voicemail.Get("/boxes/:ext/messages", r.Handler.ListVoicemailMessages)
	voicemail.Get("/messages/:id", r.Handler.GetVoicemailMessage)
	voicemail.Delete("/messages/:id", r.Handler.DeleteVoicemailMessage)
	voicemail.Post("/messages/:id/summarize", r.Handler.RequireModule(models.ModuleTranscription), r.Handler.SummarizeVoicemail)
	voicemail.Post("/messages/:id/read", r.Handler.MarkVoicemailRead)
	voicemail.Post("/messages/:id/transcribe", r.Handler.RequireModule(models.ModuleTranscription), r.Handler.TranscribeVoicemail)
	voicemail.Get("/messages/:id/stream", r.Handler.StreamVoicemailMessage)

	// Recordings
	// Recordings: the audio library and call recordings (?kind=call), which
	// check the recording module themselves.
	recordings := tenantScoped.Group("/recordings")
	recordings.Get("/", r.Handler.ListRecordings)
	recordings.Get("/config", r.Handler.GetRecordingConfig)
	recordings.Get("/:id", r.Handler.GetRecording)
	recordings.Delete("/:id", r.Handler.DeleteRecording)
	recordings.Get("/:id/stream", r.Handler.StreamRecording)
	recordings.Get("/:id/download", r.Handler.DownloadRecording)
	recordings.Put("/:id/notes", r.Handler.UpdateRecordingNotes)
	recordings.Post("/:id/summarize", r.Handler.RequireModule(models.ModuleTranscription), r.Handler.SummarizeRecording)
	recordings.Get("/:id/transcription", r.Handler.GetRecordingTranscription)
	recordings.Post("/:id/transcribe", r.Handler.RequireModule(models.ModuleTranscription), r.Handler.TranscribeRecording)

	// IVR Menus
	ivr := tenantScoped.Group("/ivr")
	ivr.Get("/menus", r.Handler.ListIVRMenus)
	ivr.Post("/menus", r.Handler.CreateIVRMenu)
	ivr.Get("/menus/:id", r.Handler.GetIVRMenu)
	ivr.Put("/menus/:id", r.Handler.UpdateIVRMenu)
	ivr.Delete("/menus/:id", r.Handler.DeleteIVRMenu)
	ivr.Post("/menus/:id/test", r.Handler.TestIVRMenu)

	// Queues
	queues := tenantScoped.Group("/queues", r.Handler.RequireModule(models.ModuleCallCenter))
	queues.Get("/", r.Handler.ListQueues)
	queues.Post("/", r.Handler.CreateQueue)
	queues.Get("/wallboard", r.Handler.GetQueueWallboard) // before /:id
	queues.Get("/skills", r.Handler.GetQueueSkills)
	queues.Put("/skills", r.Handler.SaveQueueSkills)
	queues.Get("/:id", r.Handler.GetQueue)
	queues.Put("/:id", r.Handler.UpdateQueue)
	queues.Delete("/:id", r.Handler.DeleteQueue)
	// Queue Agent Management
	queues.Get("/:id/agents", r.Handler.ListQueueAgents)
	queues.Post("/:id/agents", r.Handler.AddQueueAgent)
	queues.Delete("/:id/agents/:agentId", r.Handler.RemoveQueueAgent)
	queues.Post("/:id/agents/:agentId/pause", r.Handler.PauseQueueAgent)
	queues.Post("/:id/agents/:agentId/unpause", r.Handler.UnpauseQueueAgent)
	queues.Post("/:id/callbacks/:callbackId/cancel", r.Handler.CancelQueueCallback)

	// Ring Groups
	ringGroups := tenantScoped.Group("/ring-groups")
	ringGroups.Get("/", r.Handler.ListRingGroups)
	ringGroups.Post("/", r.Handler.CreateRingGroup)
	ringGroups.Get("/:id", r.Handler.GetRingGroup)
	ringGroups.Put("/:id", r.Handler.UpdateRingGroup)
	ringGroups.Delete("/:id", r.Handler.DeleteRingGroup)

	// Speed Dials
	speedDials := tenantScoped.Group("/speed-dials")
	speedDials.Get("/", r.Handler.ListSpeedDialGroups)
	speedDials.Post("/", r.Handler.CreateSpeedDialGroup)
	speedDials.Get("/:id", r.Handler.GetSpeedDialGroup)
	speedDials.Put("/:id", r.Handler.UpdateSpeedDialGroup)
	speedDials.Delete("/:id", r.Handler.DeleteSpeedDialGroup)

	// Conferences
	conferences := tenantScoped.Group("/conferences", r.Handler.RequireModule(models.ModuleConference))
	conferences.Get("/", r.Handler.ListConferences)
	conferences.Post("/", r.Handler.CreateConference)
	// Live Conference Control: before "/:id", which would take "/live"
	live := conferences.Group("/live", r.ConferenceHandler.LiveGuard())
	r.ConferenceHandler.LiveRoutes(func(method, path string, handler fiber.Handler) {
		if method == "GET" {
			live.Get(path, handler)
			return
		}
		live.Post(path, handler)
	})
	conferences.Get("/:id", r.Handler.GetConference)
	conferences.Put("/:id", r.Handler.UpdateConference)
	conferences.Delete("/:id", r.Handler.DeleteConference)
	// Conference Stats & Sessions
	conferences.Get("/:id/stats", r.ConferenceHandler.GetConferenceStats)
	conferences.Get("/:id/sessions", r.ConferenceHandler.GetConferenceSessions)
	conferences.Get("/sessions/:sessionId/participants", r.ConferenceHandler.GetSessionParticipants)

	// Numbers/DIDs
	numbers := tenantScoped.Group("/numbers")
	numbers.Get("/", r.Handler.ListNumbers)
	numbers.Post("/", r.Handler.CreateNumber)
	numbers.Get("/:id", r.Handler.GetNumber)
	numbers.Put("/:id", r.Handler.UpdateNumber)
	numbers.Delete("/:id", r.Handler.DeleteNumber)
	// Tenant-level: assign/unassign number to location (E911)
	numbers.Post("/:id/location", r.Handler.AssignNumberToLocation)
	numbers.Delete("/:id/location", r.Handler.UnassignNumberFromLocation)

	// Routing
	routing := tenantScoped.Group("/routing")
	routing.Get("/inbound", r.Handler.ListInboundRoutes)
	routing.Post("/inbound", r.Handler.CreateInboundRoute)
	routing.Get("/inbound/:id", r.Handler.GetInboundRoute)
	routing.Put("/inbound/:id", r.Handler.UpdateInboundRoute)
	routing.Delete("/inbound/:id", r.Handler.DeleteInboundRoute)
	routing.Post("/inbound/reorder", r.Handler.ReorderInboundRoutes)
	routing.Get("/outbound", r.Handler.ListOutboundRoutes)
	routing.Post("/outbound", r.Handler.CreateOutboundRoute)
	routing.Get("/outbound/:id", r.Handler.GetOutboundRoute)
	routing.Put("/outbound/:id", r.Handler.UpdateOutboundRoute)
	routing.Delete("/outbound/:id", r.Handler.DeleteOutboundRoute)
	routing.Post("/outbound/reorder", r.Handler.ReorderOutboundRoutes)
	routing.Post("/outbound/defaults", r.Handler.CreateDefaultUSCANRoutes)

	// Call Blocks
	routing.Get("/blocks", r.Handler.ListCallBlocks)
	routing.Post("/blocks", r.Handler.CreateCallBlock)
	routing.Post("/blocks/import", r.Handler.ImportCallBlocks)
	routing.Put("/blocks/:id", r.Handler.UpdateCallBlock)
	routing.Delete("/blocks/:id", r.Handler.DeleteCallBlock)

	// Debugger
	routing.Get("/debug", r.FSHandler.DebugDialplanTenant)
	routing.Post("/plan", r.FSHandler.ViewDialPlan)

	// Dial Plans
	dialPlans := tenantScoped.Group("/dial-plans")
	dialPlans.Get("/", r.Handler.ListDialPlans)
	dialPlans.Post("/", r.Handler.CreateDialPlan)
	dialPlans.Get("/:id", r.Handler.GetDialPlan)
	dialPlans.Put("/:id", r.Handler.UpdateDialPlan)
	dialPlans.Delete("/:id", r.Handler.DeleteDialPlan)

	// Audio: recordings, music on hold and built-in prompts. The system
	// admin's (below, under /system) are the same, for everyone.
	r.audioRoutes(tenantScoped.Group("/audio-library"), tenantScoped.Group("/media"))

	// Feature Codes
	featureCodes := tenantScoped.Group("/feature-codes")
	featureCodes.Get("/", r.Handler.ListFeatureCodes)
	featureCodes.Get("/system", r.Handler.ListSystemFeatureCodes)
	featureCodes.Get("/modules", r.Handler.ListFeatureCodeModules)
	featureCodes.Get("/functions", r.Handler.ListFeatureFunctions)
	featureCodes.Post("/provision", r.Handler.ProvisionFeatureCodeModules)
	featureCodes.Delete("/deprovision", r.Handler.DeprovisionFeatureCodeModules)
	featureCodes.Post("/", r.Handler.CreateFeatureCode)
	featureCodes.Get("/:id", r.Handler.GetFeatureCode)
	featureCodes.Put("/:id", r.Handler.UpdateFeatureCode)
	featureCodes.Delete("/:id", r.Handler.DeleteFeatureCode)

	// Time Conditions
	timeConditions := tenantScoped.Group("/time-conditions")
	timeConditions.Get("/", r.Handler.ListTimeConditions)
	timeConditions.Post("/", r.Handler.CreateTimeCondition)
	timeConditions.Get("/:id", r.Handler.GetTimeCondition)
	timeConditions.Put("/:id", r.Handler.UpdateTimeCondition)
	timeConditions.Delete("/:id", r.Handler.DeleteTimeCondition)

	// Holiday Lists
	holidays := tenantScoped.Group("/holidays")
	holidays.Get("/", r.Handler.ListHolidayLists)
	holidays.Post("/", r.Handler.CreateHolidayList)
	holidays.Get("/:id", r.Handler.GetHolidayList)
	holidays.Put("/:id", r.Handler.UpdateHolidayList)
	holidays.Delete("/:id", r.Handler.DeleteHolidayList)
	holidays.Post("/:id/sync", r.Handler.SyncHolidayList)

	// Call Flows
	callFlows := tenantScoped.Group("/call-flows")
	callFlows.Get("/", r.Handler.ListCallFlows)
	callFlows.Post("/", r.Handler.CreateCallFlow)
	callFlows.Get("/:id", r.Handler.GetCallFlow)
	callFlows.Put("/:id", r.Handler.UpdateCallFlow)
	callFlows.Delete("/:id", r.Handler.DeleteCallFlow)
	callFlows.Post("/:id/toggle", r.Handler.ToggleCallFlow)

	// CDR / Call Records
	cdr := tenantScoped.Group("/cdr")
	cdr.Get("/", r.Handler.ListCDR)
	cdr.Get("/export", r.Handler.ExportCDR) // before /:id so it is not taken as an id
	cdr.Get("/results", r.Handler.GetCallResults)
	cdr.Put("/results", r.Handler.SaveCallResults)
	cdr.Get("/:id", r.Handler.GetCDR)
	cdr.Put("/:id/note", r.Handler.SetCallNote)
	cdr.Get("/:id/journey", r.Handler.GetCDRJourney)

	// Audit Logs
	auditLogs := tenantScoped.Group("/audit-logs")
	auditLogs.Get("/", r.Handler.ListAuditLogs)
	auditLogs.Get("/export", r.Handler.ExportAuditLogs)

	// Dial Code Collision Check
	tenantScoped.Post("/check-dial-code", r.Handler.CheckDialCode)

	// Messaging (SMS/MMS)
	// The numbers list stays open with texting off: emergency alerts and
	// integrations pick from it.
	tenantScoped.Get("/messaging/numbers", r.SMSNumberHandler.ListSMSNumbers)
	msgRoutes := tenantScoped.Group("/messaging", r.Handler.RequireModule(models.ModuleTexting))
	msgRoutes.Get("/conversations", r.Handler.ListConversations)
	msgRoutes.Get("/conversations/:id", r.Handler.GetConversation)
	msgRoutes.Put("/conversations/:id/assign", r.Handler.AssignConversation)
	msgRoutes.Put("/conversations/:id/status", r.Handler.SetConversationStatus)
	msgRoutes.Post("/conversations/:id/unread", r.Handler.MarkConversationUnread)
	msgRoutes.Get("/my-numbers", r.Handler.SendableNumbers)
	msgRoutes.Get("/replies", r.Handler.GetTextReplies)
	msgRoutes.Put("/replies", r.Handler.SaveTextReplies)
	msgRoutes.Post("/send", r.Handler.SendMessage)
	msgRoutes.Get("/attachments/:id", r.Handler.InboxAttachment)
	msgRoutes.Get("/messages/:id/events", r.Handler.MessageEvents)

	// SMS Number Management
	msgRoutes.Get("/opt-outs", r.Handler.ListOptOuts)
	msgRoutes.Delete("/opt-outs/:id", r.Handler.DeleteOptOut)
	msgRoutes.Get("/settings", r.Handler.GetMessagingSettings)
	msgRoutes.Put("/settings", r.Handler.UpdateMessagingSettings)
	msgRoutes.Put("/numbers/:id/sms", r.SMSNumberHandler.ConfigureSMSNumber)
	msgRoutes.Get("/numbers/:id/assignments", r.SMSNumberHandler.ListNumberAssignments)
	msgRoutes.Post("/numbers/:id/assignments", r.SMSNumberHandler.AssignNumber)
	msgRoutes.Delete("/numbers/:id/assignments/:assignId", r.SMSNumberHandler.UnassignNumber)

	// Contacts
	contacts := tenantScoped.Group("/contacts")
	contacts.Get("/", r.Handler.ListContacts)
	contacts.Post("/", r.Handler.CreateContact)
	contacts.Get("/lookup", r.Handler.GetContactByPhone) // these before /:id
	contacts.Get("/export", r.Handler.ExportContacts)
	contacts.Get("/phonebook", r.Handler.GetPhonebook)
	contacts.Put("/phonebook", r.Handler.UpdatePhonebook)
	contacts.Post("/import/check", r.Handler.CheckContactImport)
	contacts.Post("/import", r.Handler.ImportContacts)
	contacts.Post("/delete", r.Handler.DeleteContacts)
	contacts.Get("/:id", r.Handler.GetContact)
	contacts.Put("/:id", r.Handler.UpdateContact)
	contacts.Delete("/:id", r.Handler.DeleteContact)
	contacts.Post("/:id/sync", r.Handler.SyncContact)

	// Chat System
	chat := tenantScoped.Group("/chat")
	chat.Get("/threads", r.Handler.ListChatThreads)
	chat.Post("/threads", r.Handler.CreateChatThread)
	chat.Get("/threads/:id", r.Handler.GetChatThread)
	chat.Post("/threads/:id/messages", r.Handler.SendChatMessage)

	chat.Get("/rooms", r.Handler.ListChatRooms)
	chat.Post("/rooms", r.Handler.CreateChatRoom)
	chat.Post("/rooms/:id/join", r.Handler.JoinChatRoom)

	chat.Get("/queues", r.Handler.ListChatQueues)
	chat.Post("/queues", r.Handler.CreateChatQueue)

	// Paging Groups
	paging := tenantScoped.Group("/page-groups")
	paging.Get("/", r.Handler.ListPageGroups)
	paging.Post("/", r.Handler.CreatePageGroup)
	paging.Get("/:id", r.Handler.GetPageGroup)
	paging.Put("/:id", r.Handler.UpdatePageGroup)
	paging.Delete("/:id", r.Handler.DeletePageGroup)

	// Bridges: changed by system admins only, as with trunks.
	bridges := tenantScoped.Group("/bridges")
	bridges.Get("/", r.Handler.ListBridges)
	bridges.Post("/", r.Auth.RequireSystemAdmin(), r.Handler.CreateBridge)
	bridges.Put("/:id", r.Auth.RequireSystemAdmin(), r.Handler.UpdateBridge)
	bridges.Delete("/:id", r.Auth.RequireSystemAdmin(), r.Handler.DeleteBridge)

	// Device Call Control
	deviceControl := tenantScoped.Group("/devices")
	deviceControl.Post("/:mac/hangup", r.Handler.DeviceHangup)
	deviceControl.Post("/:mac/transfer", r.Handler.DeviceTransfer)
	deviceControl.Post("/:mac/hold", r.Handler.DeviceHold)
	deviceControl.Post("/:mac/dial", r.Handler.DeviceDial)
	deviceControl.Get("/:mac/call-status", r.Handler.DeviceCallStatus)

	// Provisioning Templates (tenant-level)
	provisioning := tenantScoped.Group("/provisioning-templates")
	provisioning.Get("/", r.Handler.ListProvisioningTemplates)
	provisioning.Post("/", r.Handler.CreateProvisioningTemplate)
	provisioning.Get("/:id", r.Handler.GetProvisioningTemplate)
	provisioning.Put("/:id", r.Handler.UpdateProvisioningTemplate)
	provisioning.Delete("/:id", r.Handler.DeleteProvisioningTemplate)

	// What pickers offer, and a tenant's sounds from outside the Audio page
	media := tenantScoped.Group("/media")
	media.Get("/sounds", r.Handler.ListTenantSounds)
	media.Delete("/sounds", r.Handler.DeleteTenantSound)
	media.Get("/music/streams", r.Handler.ListHoldMusicChoices)

	greetings := tenantScoped.Group("/greetings")
	greetings.Get("/voices", r.Handler.ListTTSVoices)

	// Fax
	faxRoutes := tenantScoped.Group("/fax", r.Handler.RequireModule(models.ModuleFax))
	// Fax Boxes
	faxRoutes.Get("/boxes", r.FaxHandler.ListFaxBoxes)
	faxRoutes.Post("/boxes", r.FaxHandler.CreateFaxBox)
	faxRoutes.Get("/boxes/:boxId", r.FaxHandler.GetFaxBox)
	faxRoutes.Put("/boxes/:boxId", r.FaxHandler.UpdateFaxBox)
	faxRoutes.Delete("/boxes/:boxId", r.FaxHandler.DeleteFaxBox)

	// Fax Jobs
	faxRoutes.Get("/jobs", r.FaxHandler.ListFaxJobs)
	faxRoutes.Get("/jobs/:jobId", r.FaxHandler.GetFaxJob)
	faxRoutes.Delete("/jobs/:jobId", r.FaxHandler.DeleteFaxJob)
	faxRoutes.Get("/jobs/:jobId/download", r.FaxHandler.DownloadFax)
	faxRoutes.Post("/jobs/:jobId/read", r.FaxHandler.MarkFaxRead)
	faxRoutes.Post("/jobs/:jobId/retry", r.FaxHandler.RetryFax)
	faxRoutes.Post("/jobs/:jobId/cancel", r.FaxHandler.CancelFax)
	faxRoutes.Post("/jobs/:jobId/forward", r.FaxHandler.ForwardFax)

	// Fax Actions
	faxRoutes.Post("/prepare", r.FaxHandler.PrepareFax)
	faxRoutes.Get("/prepared/:id/pages/:n", r.FaxHandler.PreparedPage)
	faxRoutes.Post("/send", r.FaxHandler.SendFax)
	faxRoutes.Get("/active", r.FaxHandler.GetActiveFaxes)
	faxRoutes.Get("/stats", r.FaxHandler.GetFaxStats)

	// Fax Endpoints
	// Negotiation policy (tenant admins)
	faxRoutes.Get("/policy", r.FaxHandler.GetFaxPolicy)
	faxRoutes.Post("/policy/rules", r.FaxHandler.CreateFaxPolicyRule)
	faxRoutes.Put("/policy/rules/:id", r.FaxHandler.UpdateFaxPolicyRule)
	faxRoutes.Delete("/policy/rules/:id", r.FaxHandler.DeleteFaxPolicyRule)
	faxRoutes.Delete("/policy/learning/:id", r.FaxHandler.ForgetFaxNumber)
	faxRoutes.Delete("/policy/pairs", r.FaxHandler.ClearFaxPairs)
	faxRoutes.Post("/policy/dry-run", r.FaxHandler.DryRunFaxPolicy)

	faxRoutes.Get("/endpoints", r.FaxHandler.ListFaxEndpoints)
	faxRoutes.Post("/endpoints", r.FaxHandler.CreateFaxEndpoint)
	faxRoutes.Put("/endpoints/:epId", r.FaxHandler.UpdateFaxEndpoint)
	faxRoutes.Delete("/endpoints/:epId", r.FaxHandler.DeleteFaxEndpoint)
	faxRoutes.Post("/endpoints/:epId/rotate", r.FaxHandler.RotateFaxEndpointSecret)
	faxRoutes.Post("/endpoints/:epId/test", r.FaxHandler.TestFaxEndpoint)
	faxRoutes.Put("/boxes/:boxId/notify-sender", r.FaxHandler.SetFaxNotifySender)
	faxRoutes.Get("/boxes/:boxId/mailbox", r.FaxHandler.GetFaxMailbox)
	faxRoutes.Put("/boxes/:boxId/mailbox", r.FaxHandler.SaveFaxMailbox)
	faxRoutes.Post("/boxes/:boxId/mailbox/test", r.FaxHandler.TestFaxMailbox)
	faxRoutes.Post("/jobs/:jobId/deliver", r.FaxHandler.RedeliverFax)

	// Reports & Analytics
	reports := tenantScoped.Group("/reports")
	reports.Get("/call-volume", r.Handler.GetCallVolumeReport)
	reports.Get("/agent-performance", r.Handler.GetAgentPerformanceReport)
	reports.Get("/queues", r.Handler.GetQueueReport)
	reports.Get("/extension-usage", r.Handler.GetExtensionUsageReport)
	reports.Get("/kpi", r.Handler.GetKPIReport)
	reports.Get("/number-usage", r.Handler.GetNumberUsageReport)
	reports.Get("/call-quality", r.Handler.GetCallQualityReport)
	reports.Get("/call-results", r.Handler.GetCallResultsReport)
	reports.Get("/export", r.Handler.ExportReport)

	// Wake-up calls (stored and rung by services/wakeup)
	wakeups := tenantScoped.Group("/wakeup-calls")
	wakeups.Get("/", r.Handler.ListWakeupCalls)
	wakeups.Post("/", r.Handler.CreateWakeupCall)
	wakeups.Get("/:id", r.Handler.GetWakeupCall)
	wakeups.Put("/:id", r.Handler.UpdateWakeupCall)
	wakeups.Delete("/:id", r.Handler.DeleteWakeupCall)
	wakeups.Post("/:id/cancel", r.Handler.CancelWakeupCall)

	// Call Broadcast Campaigns
	broadcast := tenantScoped.Group("/broadcast")
	broadcast.Get("/", r.Handler.ListBroadcasts)
	broadcast.Post("/", r.Handler.CreateBroadcast)
	broadcast.Get("/opt-outs", r.Handler.ListBroadcastOptOuts)
	broadcast.Post("/opt-outs", r.Handler.AddBroadcastOptOuts)
	broadcast.Delete("/opt-outs/:id", r.Handler.DeleteBroadcastOptOut)
	broadcast.Get("/:id", r.Handler.GetBroadcast)
	broadcast.Put("/:id", r.Handler.UpdateBroadcast)
	broadcast.Delete("/:id", r.Handler.DeleteBroadcast)
	broadcast.Post("/:id/start", r.Handler.StartBroadcast)
	broadcast.Post("/:id/stop", r.Handler.StopBroadcast)
	broadcast.Get("/:id/recipients", r.Handler.ListBroadcastRecipients)

	// Dashboard and Operator Panel
	tenantScoped.Get("/dashboard", r.Handler.GetDashboard)
	tenantScoped.Get("/operator-panel", r.Handler.GetOperatorPanelData)

	// Live Operations
	liveOps := tenantScoped.Group("/live")
	liveOps.Post("/recording/start", r.Handler.StartCallRecording)
	liveOps.Post("/recording/stop", r.Handler.StopCallRecording)
	liveOps.Get("/calls", r.Handler.GetActiveCallsData)
	liveOps.Post("/calls/:uuid/hangup", r.Handler.HangupCallByUUID)
	liveOps.Post("/calls/:uuid/transfer", r.Handler.TransferCall)
	liveOps.Post("/calls/:uuid/park", r.Handler.ParkCall)
	liveOps.Post("/calls/:uuid/listen", r.Handler.ListenToCall)
	liveOps.Get("/listeners", r.Handler.ListListeners)
	liveOps.Post("/calls/:uuid/transcription", r.Handler.StartLiveTranscription)
	liveOps.Delete("/calls/:uuid/transcription", r.Handler.StopLiveTranscription)
	liveOps.Get("/transcriptions", r.Handler.ListLiveTranscriptions)
	liveOps.Get("/captions", r.Handler.MyCaptions)
	liveOps.Post("/captions/start", r.Handler.StartMyCaptions)
	liveOps.Post("/captions/stop", r.Handler.StopMyCaptions)
	liveOps.Post("/originate", r.Handler.OriginateCall)
	liveOps.Get("/queue-stats", r.Handler.GetLiveQueueStats)
	liveOps.Get("/registrations", r.Handler.GetDeviceRegistrations)

	// Tenant admin routes
	tenantAdmin := protected.Group("")
	tenantAdmin.Use(r.Auth.RequireTenantAdmin())
	tenantAdmin.Use(r.Tenant.RequireTenant(), r.home)
	tenantAdmin.Use(r.Auth.LimitAdmins(adminRule, nil))
	tenantAdmin.Post("/classes-of-service", r.Handler.CreateClassOfService)
	tenantAdmin.Put("/classes-of-service/:id", r.Handler.UpdateClassOfService)
	tenantAdmin.Delete("/classes-of-service/:id", r.Handler.DeleteClassOfService)

	// The tenant's own outbound routing rules
	rules := tenantAdmin.Group("/routing-rules")
	rules.Get("/", r.Handler.ListRoutingRulesOfTenant)
	rules.Post("/", r.Handler.CreateRoutingRuleOfTenant)
	rules.Post("/test", r.Handler.TryRoutingRules)
	rules.Put("/order", r.Handler.ReorderRoutingRulesOfTenant) // Must be before /:id
	rules.Put("/:id", r.Handler.UpdateRoutingRuleOfTenant)
	rules.Put("/:id/enabled", r.Handler.SwitchRoutingRuleOfTenant)
	rules.Delete("/:id", r.Handler.DeleteRoutingRuleOfTenant)

	// Trunks the tenant adds itself, when its provider allows it
	tenantTrunks := tenantAdmin.Group("/trunks")
	tenantTrunks.Get("/", r.Handler.ListTenantTrunks)
	tenantTrunks.Post("/", r.Handler.CreateTenantTrunk)
	tenantTrunks.Put("/:id", r.Handler.UpdateTenantTrunk)
	tenantTrunks.Delete("/:id", r.Handler.DeleteTenantTrunk)

	// Lists of numbers that rules match
	numberLists := tenantAdmin.Group("/number-lists")
	numberLists.Get("/", r.Handler.ListNumberLists)
	numberLists.Post("/", r.Handler.CreateNumberList)
	numberLists.Put("/:id", r.Handler.UpdateNumberList)
	numberLists.Delete("/:id", r.Handler.DeleteNumberList)
	numberLists.Get("/:id/numbers", r.Handler.NumbersOnList)
	numberLists.Post("/:id/refresh", r.Handler.RefreshNumberList)

	// How many outside calls may be made, and where abroad
	limits := tenantAdmin.Group("/call-limits")
	limits.Get("/", r.Handler.ListCallLimits)
	limits.Post("/", r.Handler.SaveCallLimit)
	limits.Put("/countries", r.Handler.SetCallCountries)
	limits.Post("/hits/:id/allow", r.Handler.AllowCallsAgain)
	limits.Put("/:id", r.Handler.SaveCallLimit)
	limits.Delete("/:id", r.Handler.DeleteCallLimit)

	// Codes callers enter for rules that ask for one
	codes := tenantAdmin.Group("/account-codes")
	codes.Get("/", r.Handler.ListAccountCodes)
	codes.Post("/", r.Handler.CreateAccountCode)
	codes.Post("/import", r.Handler.ImportAccountCodes)
	codes.Put("/check", r.Handler.SetAccountCodeCheck)
	codes.Post("/check/test", r.Handler.TryAccountCodeCheck)
	codes.Put("/:id", r.Handler.UpdateAccountCode)
	codes.Delete("/:id", r.Handler.DeleteAccountCode)

	// Tenant users management
	users := tenantAdmin.Group("/users")
	users.Get("/", r.Handler.ListUsers)
	users.Post("/", r.Handler.CreateUser)
	users.Get("/:id", r.Handler.GetUser)
	users.Put("/:id", r.Handler.UpdateUser)
	users.Delete("/:id", r.Handler.DeleteUser)
	users.Post("/:id/sessions/end", r.Handler.EndUserSessions)
	users.Post("/:id/mfa/reset", r.Handler.ResetUserMFA)

	// What the tenant's admins may see and change
	permissionGroups := tenantAdmin.Group("/permission-groups")
	permissionGroups.Get("/", r.Handler.ListPermissionGroups)
	permissionGroups.Post("/", r.Handler.CreatePermissionGroup)
	permissionGroups.Put("/:id", r.Handler.UpdatePermissionGroup)
	permissionGroups.Delete("/:id", r.Handler.DeletePermissionGroup)

	// System admin routes
	system := protected.Group("/system")
	system.Use(r.Auth.RequireSystemAdmin(), r.chosen, r.Handler.TellOthers(r.Changed))

	system.Get("/bell", r.Handler.GetBell)
	system.Put("/bell/seen", r.Handler.SeeBell)

	// The system's single sign-on provider, for system admins
	system.Get("/sso-providers", r.Handler.ListIdentityProviders)
	system.Post("/sso-providers", r.Handler.CreateIdentityProvider)
	system.Put("/sso-providers/:id", r.Handler.UpdateIdentityProvider)
	system.Delete("/sso-providers/:id", r.Handler.DeleteIdentityProvider)

	// System-wide email templates, which tenants inherit
	sysEmail := system.Group("/email-templates", r.Handler.SystemEmailScope)
	sysEmail.Get("/", r.Handler.ListEmailTemplates)
	sysEmail.Put("/:kind", r.Handler.UpdateEmailTemplate)
	sysEmail.Delete("/:kind", r.Handler.ResetEmailTemplate)
	sysEmail.Post("/:kind/test", r.Handler.TestEmailTemplate)

	// The email server for system mail
	system.Get("/email", r.Handler.GetSystemEmail)
	system.Put("/email", r.Handler.UpdateSystemEmail)
	system.Post("/email/test", r.Handler.TestSystemEmail)

	// With several servers: the one that has the file, or the tenant.
	ofBackup, ofExport, ofImport := r.has(&models.Backup{}), r.has(&models.TenantExport{}), r.has(&models.TenantImport{})
	ofTenant := r.has(&models.Tenant{})

	// System backups
	system.Get("/backups", r.Handler.ListBackups)
	system.Post("/backups", r.Handler.RunBackup)
	system.Put("/backups/settings", r.Handler.UpdateBackupSettings)
	system.Post("/backups/offsite/test", r.Handler.TestBackupOffsite)
	system.Post("/backups/:id/upload", ofBackup, r.Handler.UploadBackup)
	system.Post("/backups/:id/link", ofBackup, r.Handler.BackupDownloadLink)
	system.Delete("/backups/:id", ofBackup, r.Handler.DeleteBackup)
	system.Get("/tenants/:id/exports", r.Handler.ListTenantExports)
	system.Post("/tenants/:id/exports", ofTenant, r.Handler.ExportTenant)
	system.Post("/tenant-exports/:id/link", ofExport, r.Handler.TenantExportLink)
	system.Delete("/tenant-exports/:id", ofExport, r.Handler.DeleteTenantExport)
	system.Post("/tenant-imports", r.Handler.NewTenantImport)
	system.Get("/tenant-imports/:id", ofImport, r.Handler.GetTenantImport)
	system.Put("/tenant-imports/:id/upload", ofImport, r.Handler.UploadTenantImport)
	system.Post("/tenant-imports/:id/preview", ofImport, r.Handler.PreviewTenantImport)
	system.Post("/tenant-imports/:id/import", ofImport, r.Handler.RunTenantImport)
	system.Delete("/tenant-imports/:id", ofImport, r.Handler.DeleteTenantImport)

	// Tenants management
	tenants := system.Group("/tenants")
	tenants.Get("/", r.Handler.ListTenants)
	tenants.Post("/", r.roomiest, r.Handler.CreateTenant)
	// New-tenant wizard: checks the spec (?dry_run=true) or creates it all
	tenants.Post("/setup", r.roomiest, r.Handler.SetupTenant)
	tenants.Get("/:id", r.Handler.GetTenant)
	tenants.Put("/:id", ofTenant, r.Handler.UpdateTenant)
	tenants.Get("/:id/routing", r.Handler.GetTenantRouting)
	tenants.Put("/:id/routing", ofTenant, r.Handler.SetTenantRouting)
	tenants.Get("/:id/modules", r.Handler.ListTenantModulesByID)
	tenants.Put("/:id/modules/:key", ofTenant, r.Handler.SetTenantModuleByID)
	tenants.Delete("/:id", ofTenant, r.Handler.DeleteTenant)
	tenants.Get("/:id/deletion-preview", ofTenant, r.Handler.PreviewTenantDeletion)
	// To another server, which does it
	tenants.Get("/:id/move", r.Handler.GetTenantMove)
	tenants.Get("/:id/move/preview", ofTenant, r.Handler.PreviewTenantMove)
	tenants.Post("/:id/move", r.chosen, r.Handler.MoveTenant)
	tenants.Delete("/:id/move", r.Handler.CancelTenantMove)

	// System Numbers (centralized pool)
	sysNumbers := system.Group("/numbers")
	sysNumbers.Get("/", r.Handler.ListSystemNumbers)
	sysNumbers.Post("/", r.Handler.CreateSystemNumber)
	sysNumbers.Get("/:id", r.Handler.GetSystemNumber)
	sysNumbers.Put("/:id", r.Handler.UpdateSystemNumber)
	sysNumbers.Delete("/:id", r.Handler.DeleteSystemNumber)
	sysNumbers.Post("/:id/assign", r.Handler.AssignNumberToTenant)
	sysNumbers.Post("/:id/unassign", r.Handler.UnassignNumber)

	// Number Groups (outbound routing groups)
	numberGroups := system.Group("/number-groups")
	numberGroups.Get("/", r.Handler.ListNumberGroups)
	numberGroups.Post("/", r.Handler.CreateNumberGroup)
	numberGroups.Get("/:id", r.Handler.GetNumberGroup)
	numberGroups.Put("/:id", r.Handler.UpdateNumberGroup)
	numberGroups.Delete("/:id", r.Handler.DeleteNumberGroup)
	numberGroups.Post("/:id/reorder-gateways", r.Handler.ReorderGroupGateways)
	// Outbound routing rules (per group)
	numberGroups.Get("/:id/routing-rules", r.Handler.ListRoutingRules)
	numberGroups.Post("/:id/routing-rules", r.Handler.CreateRoutingRule)
	numberGroups.Put("/:id/routing-rules/:ruleId", r.Handler.UpdateRoutingRule)
	numberGroups.Delete("/:id/routing-rules/:ruleId", r.Handler.DeleteRoutingRule)
	numberGroups.Post("/:id/routing-rules/reorder", r.Handler.ReorderRoutingRules)

	// Tenant Profiles
	profiles := system.Group("/tenant-profiles")
	profiles.Get("/", r.Handler.ListTenantProfiles)
	profiles.Post("/", r.Handler.CreateTenantProfile)
	profiles.Get("/:id", r.Handler.GetTenantProfile)
	profiles.Put("/:id", r.Handler.UpdateTenantProfile)
	profiles.Get("/:id/modules", r.Handler.GetProfileModules)
	profiles.Put("/:id/modules/:key", r.Handler.SetProfileModule)
	profiles.Get("/:id/settings", r.Handler.GetProfileSettings)
	profiles.Put("/:id/settings/:module/:key", r.Handler.SetProfileSetting)
	profiles.Delete("/:id", r.Handler.DeleteTenantProfile)

	// Numbers blocked for every tenant
	providerBlocks := system.Group("/call-blocks")
	providerBlocks.Get("/", r.Handler.ListProviderBlocks)
	providerBlocks.Post("/", r.Handler.SaveProviderBlock)
	providerBlocks.Post("/import", r.Handler.ImportProviderBlocks)
	providerBlocks.Put("/:id", r.Handler.SaveProviderBlock)
	providerBlocks.Delete("/:id", r.Handler.DeleteProviderBlock)

	// Limits on tenants' outside calls
	providerLimits := system.Group("/call-limits")
	providerLimits.Get("/", r.Handler.ListProviderLimits)
	providerLimits.Post("/", r.Handler.SaveProviderLimit)
	providerLimits.Post("/hits/:id/allow", r.Handler.AllowTenantCallsAgain)
	providerLimits.Put("/:id", r.Handler.SaveProviderLimit)
	providerLimits.Delete("/:id", r.Handler.DeleteProviderLimit)

	countries := system.Group("/countries")
	countries.Get("/", r.Handler.ListCountries)
	countries.Post("/", r.Handler.SaveCountry)
	countries.Put("/:code", r.Handler.SaveCountry)
	countries.Delete("/:code", r.Handler.DeleteCountry)

	// Gateways
	emergencyRoutes := system.Group("/emergency-routes")
	emergencyRoutes.Get("/", r.Handler.ListEmergencyRoutes)
	emergencyRoutes.Get("/check", r.Handler.CheckEmergencyRoutes)
	emergencyRoutes.Post("/", r.Handler.SaveEmergencyRoute)
	emergencyRoutes.Put("/:id", r.Handler.SaveEmergencyRoute)
	emergencyRoutes.Delete("/:id", r.Handler.DeleteEmergencyRoute)

	systemLists := system.Group("/number-lists", r.Handler.ProviderLists)
	systemLists.Get("/", r.Handler.ListNumberLists)
	systemLists.Post("/", r.Handler.CreateNumberList)
	systemLists.Put("/:id", r.Handler.UpdateNumberList)
	systemLists.Delete("/:id", r.Handler.DeleteNumberList)
	systemLists.Get("/:id/numbers", r.Handler.NumbersOnList)
	systemLists.Post("/:id/refresh", r.Handler.RefreshNumberList)

	outboundRoutes := system.Group("/outbound-routes")
	outboundRoutes.Get("/", r.Handler.ListSystemOutboundRoutes)
	outboundRoutes.Post("/", r.Handler.CreateSystemOutboundRoute)
	outboundRoutes.Post("/usual", r.Handler.AddUsualRoutes)
	outboundRoutes.Put("/:id", r.Handler.UpdateSystemOutboundRoute)
	outboundRoutes.Delete("/:id", r.Handler.DeleteSystemOutboundRoute)

	gateways := system.Group("/gateways")
	gateways.Get("/", r.Handler.ListGateways)
	gateways.Post("/", r.Handler.CreateGateway)
	gateways.Get("/status", r.Handler.GetGatewayStatus) // Must be before /:id
	gateways.Get("/:id", r.Handler.GetGateway)
	gateways.Post("/:id/restart", r.signsIn, r.Handler.RestartGateway)
	gateways.Put("/:id", r.Handler.UpdateGateway)
	gateways.Delete("/:id", r.Handler.DeleteGateway)

	// SIP Profiles
	sipProfiles := system.Group("/sip-profiles")
	sipProfiles.Get("/", r.Handler.ListSIPProfiles)
	sipProfiles.Post("/", r.Handler.CreateSIPProfile)
	sipProfiles.Post("/sync", r.Handler.SyncSIPProfiles) // Import from disk
	sipProfiles.Get("/:id", r.Handler.GetSIPProfile)
	sipProfiles.Put("/:id", r.Handler.UpdateSIPProfile)
	sipProfiles.Delete("/:id", r.Handler.DeleteSIPProfile)

	// Sofia Control (live FreeSWITCH commands)
	sofia := system.Group("/sofia")
	sofia.Get("/status", r.Handler.GetSofiaStatus)
	sofia.Get("/profiles/:name/status", r.Handler.GetSofiaProfileStatus)
	sofia.Get("/profiles/:name/registrations", r.Handler.GetSofiaProfileRegistrations)
	sofia.Get("/profiles/:name/gateways", r.Handler.GetSofiaGatewayStatus)
	sofia.Post("/profiles/:name/restart", r.Handler.RestartSofiaProfile)
	sofia.Post("/profiles/:name/start", r.Handler.StartSofiaProfile)
	sofia.Post("/profiles/:name/stop", r.Handler.StopSofiaProfile)
	sofia.Post("/reload-xml", r.Handler.ReloadSofiaXML)

	// System settings
	settings := system.Group("/settings")
	// Inherited settings: system-wide values, which plans and tenants override
	settings.Get("/values", r.Handler.GetSystemSettingValues)
	settings.Put("/values/:module/:key", r.Handler.SetSystemSettingValue)

	// System logs
	logs := system.Group("/logs")
	logs.Get("/", r.Handler.GetSystemLogs)

	// Messaging providers (system-level)
	msgProviders := system.Group("/messaging-providers")
	msgProviders.Get("/", r.Handler.ListMessagingProviders)
	msgProviders.Post("/", r.Handler.CreateMessagingProvider)
	msgProviders.Get("/:id", r.Handler.GetMessagingProvider)
	msgProviders.Put("/:id", r.Handler.UpdateMessagingProvider)
	msgProviders.Delete("/:id", r.Handler.DeleteMessagingProvider)
	msgProviders.Post("/:id/default", r.Handler.MakeDefaultMessagingProvider)
	msgProviders.Get("/:id/requests", r.Handler.MessagingProviderRequests)

	// Speech providers (transcription), system-level
	system.Get("/ai-usage", r.Handler.GetAIUsage)
	speechProfiles := system.Group("/speech-profiles")
	speechProfiles.Get("/", r.Handler.ListSpeechProfiles)
	speechProfiles.Post("/", r.Handler.CreateSpeechProfile)
	speechProfiles.Put("/:id", r.Handler.UpdateSpeechProfile)
	speechProfiles.Delete("/:id", r.Handler.DeleteSpeechProfile)
	speechProfiles.Post("/:id/default", r.Handler.MakeDefaultSpeechProfile)
	speechProfiles.Post("/:id/test", r.Handler.TestSpeechProfile)
	speechProfiles.Get("/:id/voices", r.Handler.SpeechProfileVoices)
	speechProfiles.Post("/:id/speak", r.Handler.SpeakSpeechProfile)
	llmProfiles := system.Group("/llm-profiles")
	llmProfiles.Get("/", r.Handler.ListLLMProfiles)
	llmProfiles.Post("/", r.Handler.CreateLLMProfile)
	llmProfiles.Put("/:id", r.Handler.UpdateLLMProfile)
	llmProfiles.Delete("/:id", r.Handler.DeleteLLMProfile)
	llmProfiles.Post("/:id/default", r.Handler.MakeDefaultLLMProfile)
	llmProfiles.Post("/:id/test", r.Handler.TestLLMProfile)
	systemSummaryTemplates := system.Group("/summary-templates")
	systemSummaryTemplates.Get("/", r.Handler.ListSystemSummaryTemplates)
	systemSummaryTemplates.Put("/:kind", r.Handler.SaveSystemSummaryTemplate)
	systemSummaryTemplates.Delete("/:kind", r.Handler.ResetSystemSummaryTemplate)
	systemSummaryTemplates.Post("/:kind/preview", r.Handler.PreviewSystemSummaryTemplate)

	// Messaging numbers (per-provider phone numbers)
	msgNumbers := system.Group("/messaging-numbers")
	msgNumbers.Get("/", r.Handler.ListMessagingNumbers)
	msgNumbers.Post("/", r.Handler.CreateMessagingNumber)
	msgNumbers.Put("/:id", r.Handler.UpdateMessagingNumber)
	msgNumbers.Delete("/:id", r.Handler.DeleteMessagingNumber)

	// Global dial plans
	dialplans := system.Group("/dialplans")
	dialplans.Get("/", r.Handler.ListGlobalDialplans)
	dialplans.Post("/", r.Handler.CreateGlobalDialplan)
	dialplans.Put("/order", r.Handler.ReorderGlobalDialplans) // Must be before /:id
	dialplans.Get("/:id", r.Handler.GetGlobalDialplan)
	dialplans.Put("/:id", r.Handler.UpdateGlobalDialplan)
	dialplans.Delete("/:id", r.Handler.DeleteGlobalDialplan)

	// Access Control Lists (ACLs)
	acls := system.Group("/acls")
	acls.Get("/", r.Handler.ListACLs)
	acls.Post("/", r.Handler.CreateACL)
	acls.Get("/:id", r.Handler.GetACL)
	acls.Put("/:id", r.Handler.UpdateACL)
	acls.Delete("/:id", r.Handler.DeleteACL)
	// ACL nodes (entries)
	acls.Post("/:id/nodes", r.Handler.CreateACLNode)
	acls.Put("/:id/nodes/:nodeId", r.Handler.UpdateACLNode)
	acls.Delete("/:id/nodes/:nodeId", r.Handler.DeleteACLNode)

	// Audio every tenant hears or can use
	r.audioRoutes(system.Group("/audio-library", r.leader, handlers.SharedAudio), system.Group("/media", r.leader, handlers.SharedAudio))

	// System status
	system.Get("/status", r.Handler.GetSystemStatus)
	system.Get("/stats", r.Handler.GetSystemStats)
	system.Get("/servers", r.Handler.ListServers)
	system.Delete("/servers/:name", r.Handler.ForgetServer)
	system.Post("/servers/:name/move-tenants", r.chosen, r.Handler.MoveServersTenants)

	// Security - Banned IPs
	security := system.Group("/security")
	security.Get("/status", r.Handler.GetSecurityStatus)
	security.Get("/banned-ips", r.Handler.ListBannedIPs)
	security.Post("/banned-ips", r.Handler.BanIP)
	security.Delete("/banned-ips/:ip", r.Handler.UnbanIP)

	// Device Templates (system-level master templates)
	sysDeviceTemplates := system.Group("/device-templates")
	sysDeviceTemplates.Get("/", r.Handler.ListSystemDeviceTemplates)
	sysDeviceTemplates.Post("/", r.Handler.CreateSystemDeviceTemplate)
	sysDeviceTemplates.Get("/:id", r.Handler.GetSystemDeviceTemplate)
	sysDeviceTemplates.Put("/:id", r.Handler.UpdateSystemDeviceTemplate)
	sysDeviceTemplates.Delete("/:id", r.Handler.DeleteSystemDeviceTemplate)
	sysDeviceTemplates.Get("/:id/diff", r.Handler.DiffSystemDeviceTemplate)

	// Device Manufacturers (configurable groupings)
	manufacturers := system.Group("/device-manufacturers")
	manufacturers.Get("/", r.Handler.ListDeviceManufacturers)
	manufacturers.Post("/", r.Handler.CreateDeviceManufacturer)
	manufacturers.Put("/:id", r.Handler.UpdateDeviceManufacturer)
	manufacturers.Delete("/:id", r.Handler.DeleteDeviceManufacturer)

	// Firmware Management
	firmware := system.Group("/firmware")
	firmware.Get("/", r.leader, r.Handler.ListFirmware)
	firmware.Post("/", r.leader, r.Handler.CreateFirmware)
	firmware.Get("/:id", r.leader, r.Handler.GetFirmware)
	firmware.Put("/:id", r.leader, r.Handler.UpdateFirmware)
	firmware.Delete("/:id", r.leader, r.Handler.DeleteFirmware)
	firmware.Put("/:id/upload", r.leader, r.Handler.UploadFirmware)
	firmware.Post("/:id/set-default", r.leader, r.Handler.SetDefaultFirmware)
	firmware.Post("/:id/tell", r.Handler.TellFirmwarePhones)
	firmware.Post("/:id/phones/:device", r.phone, r.Handler.TryFirmware)
	firmware.Delete("/:id/phones/:device", r.phone, r.Handler.UntryFirmware)

	// Config Inspector (System)
	system.Get("/xml/debug", r.FSHandler.DebugXML)
	system.Get("/config/files", r.FSHandler.ListConfigDirectory)
	system.Get("/config/file", r.FSHandler.ReadConfigFile)

	// User portal routes
	user := protected.Group("/user", r.home)
	user.Get("/devices", r.Handler.GetUserDevices)
	user.Get("/call-history", r.Handler.GetUserCallHistory)
	user.Get("/voicemail", r.Handler.RequireModule(models.ModuleVoicemail), r.Handler.GetUserVoicemail)
	user.Get("/settings", r.Handler.GetUserSettings)
	user.Put("/settings", r.Handler.UpdateUserSettings)

	// User AI Greeting (voicemail)
	user.Get("/greetings", r.Handler.ListUserGreetings)
	user.Post("/greetings", r.Handler.CreateUserGreeting)
	user.Post("/greetings/listen", r.Handler.ListenToGreeting)
	user.Put("/greetings/:id", r.Handler.UpdateUserGreeting)
	user.Delete("/greetings/:id", r.Handler.DeleteUserGreeting)
	user.Post("/greetings/:id/activate", r.Handler.ActivateUserGreeting)
	user.Get("/greetings/:id/stream", r.Handler.StreamUserGreeting)

	// Extension portal routes (for extension panel / web client)
	extPortal := protected.Group("/extension/portal")
	extPortal.Use(r.Tenant.RequireTenant(), r.home)
	// Open to every admin with an extension; counts follow their group.
	extPortal.Use(r.Auth.LimitAdmins(func(*fiber.Ctx) (middleware.AdminRule, bool) { return middleware.AdminRule{Any: true}, true }, nil))
	extPortal.Get("/devices", r.Handler.GetExtensionDevices)
	extPortal.Get("/call-history", r.Handler.GetExtensionCallHistory)
	extPortal.Get("/call-results", r.Handler.GetCallResults)
	extPortal.Get("/call-note", r.Handler.GetMyCallNote)
	extPortal.Put("/call-note/:uuid", r.Handler.SetMyCallNote)
	extPortal.Get("/voicemail", r.Handler.RequireModule(models.ModuleVoicemail), r.Handler.GetExtensionVoicemail)
	extPortal.Get("/unread", r.Handler.GetUnread)
	extPortal.Get("/settings", r.Handler.GetExtensionSettings)
	extPortal.Put("/settings", r.Handler.UpdateExtensionSettings)
	// The signed-in user's extension only. edit is for changes, which its
	// profile may not allow.
	own, edit := r.Handler.PortalCallHandling, r.Handler.PortalCallEdit
	extPortal.Get("/call-handling", own(r.Handler.GetCallHandling))
	extPortal.Put("/call-handling", own(r.Handler.UpdatePortalCallHandling))
	extPortal.Post("/call-handling/try", own(r.Handler.TryCallHandling))
	extPortal.Get("/call-handling/choices", own(r.Handler.GetCallHandlingChoices))
	extPortal.Get("/destinations", own(r.Handler.GetPortalDestinations))
	extPortal.Post("/call-rules", edit(r.Handler.CreateCallHandlingRule))
	extPortal.Post("/call-rules/reorder", edit(r.Handler.ReorderCallHandlingRules))
	extPortal.Put("/call-rules/:ruleId", edit(r.Handler.UpdateCallHandlingRule))
	extPortal.Delete("/call-rules/:ruleId", edit(r.Handler.DeleteCallHandlingRule))
	extPortal.Put("/password", r.Handler.ChangeExtensionPassword)
	extPortal.Get("/contacts", r.Handler.GetExtensionContacts)
	extPortal.Get("/contacts/lookup", r.Handler.LookupExtensionContact)
	extPortal.Get("/directory", r.Handler.GetExtensionDirectory)
	extPortal.Get("/directory/status", r.Handler.GetDirectoryStatus)
	extPortal.Get("/status", r.Handler.GetPortalStatus)
	extPortal.Put("/status", r.Handler.SetPortalStatus)
	extPortal.Put("/status/saved", r.Handler.SavePortalStatuses)
	extPortal.Post("/contacts", r.Handler.CreateExtensionContact)
	extPortal.Put("/contacts/:id", r.Handler.UpdateExtensionContact)
	extPortal.Delete("/contacts/:id", r.Handler.DeleteExtensionContact)
	extPortal.Get("/webrtc-config", r.Handler.GetWebRTCConfig)
	extPortal.Get("/push", r.Handler.GetPushKey)
	extPortal.Put("/push/:user", r.Handler.SubscribePush)
	extPortal.Delete("/push/:user", r.Handler.UnsubscribePush)

	// WebSocket endpoint for real-time events
	r.App.Get("/api/ws", r.Handler.HandleWebSocket)

	// Telnyx Webhooks (public — verified via webhook signature, no JWT)
	webhooks := r.App.Group("/api/webhooks")
	webhooks.Post("/telnyx/inbound", r.WebhookHandler.TelnyxInbound)
	webhooks.Post("/telnyx/status", r.WebhookHandler.TelnyxStatus)
	webhooks.Post("/messaging/:uuid/inbound", r.WebhookHandler.ConnectorInbound)
	webhooks.Post("/messaging/:uuid/status", r.WebhookHandler.ConnectorStatus)

	// The old MAC-only /provisioning/:mac/:filename route is gone: a MAC
	// address is guessable and the response carries SIP passwords. Phones use
	// /api/provision/:tenant/:secret/:mac instead.

	log.Info("All routes loaded successfully")
}

// Listen starts the HTTP server
func (r *Router) Listen(addr string) {
	log.Infof("Starting server on %s", addr)
	if err := r.App.Listen(addr); err != nil {
		log.Fatalf("Failed to start server: %v", err)
	}
}

// audioRoutes are the Audio page's: recordings (library), and music on hold
// and built-in prompts (media).
func (r *Router) audioRoutes(library, media *group) {
	library.Get("/", r.Handler.ListMediaFiles)
	library.Post("/", r.Handler.UploadMediaFile)
	library.Get("/voices", r.Handler.ListTTSVoices)
	library.Post("/voices/listen", r.Handler.ListenToVoice)
	library.Post("/speak", r.Handler.SpeakMediaFile)
	library.Get("/phrases", r.Handler.ListPhrases)
	library.Post("/phrases", r.Handler.CreatePhrase)
	library.Post("/phrases/listen", r.Handler.ListenToPhrase)
	library.Put("/phrases/:id", r.Handler.UpdatePhrase)
	library.Delete("/phrases/:id", r.Handler.DeletePhrase)
	library.Put("/:id", r.Handler.UpdateMediaFile)
	library.Put("/:id/file", r.Handler.ReplaceMediaFile)
	library.Delete("/:id", r.Handler.DeleteMediaFile)
	library.Get("/:id/stream", r.Handler.StreamMediaFile)

	media.Get("/playlists", r.Handler.ListPlaylists)
	media.Post("/playlists", r.Handler.CreatePlaylist)
	media.Put("/playlists/default", r.Handler.SetDefaultMusic)
	media.Put("/playlists/:key", r.Handler.RenamePlaylist)
	media.Delete("/playlists/:key", r.Handler.DeletePlaylist)
	media.Post("/playlists/:key/tracks", r.Handler.AddTrack)
	media.Delete("/playlists/:key/tracks", r.Handler.DeleteTrack)
	media.Get("/playlists/:key/tracks/stream", r.Handler.StreamTrack)

	media.Get("/prompts", r.Handler.ListPrompts)
	media.Post("/prompts", r.Handler.ReplacePrompt)
	media.Delete("/prompts", r.Handler.RestorePrompt)
	media.Get("/prompts/stream", r.Handler.StreamPrompt)
}
