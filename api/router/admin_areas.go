package router

import (
	"callsign/middleware"
	"callsign/models"
	"strings"

	"github.com/gofiber/fiber/v2"
)

// Which area of the admin pages each tenant route belongs to, for admins
// with a permission group (models/permission_group.go). A path covers
// everything below it unless a longer one says otherwise. Reading needs
// view and anything else needs manage. Where two areas are named, either
// will do.
//
// A new tenant route has to be covered here; TestEveryAdminRouteHasAnArea
// says so. Until it is, only admins with full access can use it.
var routeAreas = map[string][]models.AdminArea{
	"/api/live":           {models.AreaLive},
	"/api/dashboard":      {models.AreaLive},
	"/api/operator-panel": {models.AreaLive},
	// Working someone's desk phone
	"/api/devices/:mac/hangup":      {models.AreaLive},
	"/api/devices/:mac/transfer":    {models.AreaLive},
	"/api/devices/:mac/hold":        {models.AreaLive},
	"/api/devices/:mac/dial":        {models.AreaLive},
	"/api/devices/:mac/call-status": {models.AreaLive},

	"/api/cdr":        {models.AreaHistory},
	"/api/reports":    {models.AreaHistory},
	"/api/recordings": {models.AreaRecordings},

	"/api/extensions":         {models.AreaExtensions},
	"/api/extensions/status":  {models.AreaExtensions, models.AreaLive},
	"/api/extension-profiles": {models.AreaExtensions},
	"/api/classes-of-service": {models.AreaExtensions},
	"/api/feature-codes":      {models.AreaExtensions},
	"/api/speed-dials":        {models.AreaExtensions},
	"/api/page-groups":        {models.AreaExtensions},
	"/api/voicemail":          {models.AreaVoicemail},

	"/api/devices":                    {models.AreaDevices},
	"/api/device-profiles":            {models.AreaDevices},
	"/api/device-templates":           {models.AreaDevices},
	"/api/provisioning-templates":     {models.AreaDevices},
	"/api/tenant/provisioning-secret": {models.AreaDevices},
	"/api/signed-in":                  {models.AreaDevices},
	"/api/registrations":              {models.AreaDevices},

	"/api/numbers":         {models.AreaNumbers},
	"/api/routing/inbound": {models.AreaNumbers},
	"/api/routing/blocks":  {models.AreaNumbers},

	"/api/time-conditions": {models.AreaHours},
	"/api/holidays":        {models.AreaHours},
	"/api/call-flows":      {models.AreaHours},
	"/api/call-map":        {models.AreaHours, models.AreaInbound, models.AreaNumbers},

	"/api/ivr":              {models.AreaInbound},
	"/api/ring-groups":      {models.AreaInbound},
	"/api/queues":           {models.AreaInbound},
	"/api/bridges":          {models.AreaInbound},
	"/api/queues/wallboard": {models.AreaLive, models.AreaInbound},
	// A supervisor's work, from the wallboard
	"/api/queues/:id/agents/:agentId/pause":        {models.AreaLive, models.AreaInbound},
	"/api/queues/:id/agents/:agentId/unpause":      {models.AreaLive, models.AreaInbound},
	"/api/queues/:id/callbacks/:callbackId/cancel": {models.AreaLive, models.AreaInbound},

	"/api/routing":       {models.AreaOutbound},
	"/api/routing-rules": {models.AreaOutbound},
	"/api/dial-plans":    {models.AreaOutbound},
	"/api/trunks":        {models.AreaOutbound},
	"/api/number-lists":  {models.AreaOutbound},
	"/api/account-codes": {models.AreaOutbound},
	"/api/call-limits":   {models.AreaOutbound},

	"/api/messaging":    {models.AreaMessages},
	"/api/chat":         {models.AreaMessages},
	"/api/contacts":     {models.AreaMessages},
	"/api/fax":          {models.AreaFax},
	"/api/conferences":  {models.AreaConferences},
	"/api/broadcast":    {models.AreaBroadcasts},
	"/api/wakeup-calls": {models.AreaBroadcasts},

	"/api/audio-library": {models.AreaAudio},
	// Hears a voice, from the menus and settings that pick one
	"/api/audio-library/voices/listen":  {models.AreaAudio, models.AreaInbound, models.AreaBroadcasts, models.AreaSettings, models.AreaVoicemail},
	"/api/audio-library/phrases/listen": {models.AreaAudio, models.AreaInbound, models.AreaBroadcasts},
	"/api/media":                        {models.AreaAudio},
	"/api/greetings":                    {models.AreaAudio, models.AreaVoicemail},

	"/api/usage":                     {models.AreaSettings},
	"/api/tenant/settings":           {models.AreaSettings},
	"/api/tenant/settings/extension": {models.AreaExtensions},
	"/api/tenant/branding":           {models.AreaSettings},
	"/api/tenant/messaging":          {models.AreaSettings},
	"/api/tenant/modules":            {models.AreaSettings},
	"/api/tenant/setup-checklist":    {models.AreaSettings},
	"/api/tenant/ai-usage":           {models.AreaSettings},
	"/api/tenant/speech-profiles":    {models.AreaSettings},
	"/api/tenant/llm-profiles":       {models.AreaSettings},
	"/api/tenant/summary-templates":  {models.AreaSettings},
	"/api/tenant/locations":          {models.AreaSettings},
	"/api/tenant/sites":              {models.AreaSettings},
	"/api/tenant/emergency-alerts":   {models.AreaSettings},
	"/api/tenant/emergency-calls":    {models.AreaSettings},
	"/api/tenant/emergency-routing":  {models.AreaSettings},
}

// fullAdminRoutes decide what others may do, show what everyone did, or
// send the tenant's data and sign-in emails elsewhere. No group opens them.
var fullAdminRoutes = map[string]bool{
	"/api/users":                  true,
	"/api/permission-groups":      true,
	"/api/tenant/sign-in-policy":  true,
	"/api/tenant/sso-providers":   true,
	"/api/tenant/api-keys":        true,
	"/api/tenant/integrations":    true,
	"/api/tenant/smtp":            true,
	"/api/tenant/email-templates": true,
	"/api/audit-logs":             true,
}

// anyAdminRoutes are what the pages of every area need: the names to pick
// from, and how numbers are written. Two answer with less to an admin
// outside their area: the extension list (names and numbers) and the tenant
// settings (nothing secret).
var anyAdminRoutes = map[string]bool{
	"GET /api/bell":                   true, // the alerts of their own areas
	"PUT /api/bell/seen":              true,
	"GET /api/destinations":           true,
	"GET /api/destinations/usage":     true,
	"GET /api/call-handling/choices":  true,
	"GET /api/dial-codes/check":       true,
	"POST /api/check-dial-code":       true,
	"GET /api/extensions":             true,
	"GET /api/numbers":                true,
	"GET /api/time-conditions":        true,
	"GET /api/messaging/numbers":      true,
	"GET /api/tenant/locations":       true,
	"GET /api/tenant/sites":           true,
	"GET /api/tenant/modules":         true,
	"GET /api/tenant/settings":        true,
	"GET /api/tenant/settings/values": true,
	"GET /api/audio-library":          true,
	"GET /api/audio-library/voices":   true,
	"GET /api/audio-library/phrases":  true,
	"GET /api/media/sounds":           true,
	"GET /api/media/playlists":        true,
	"GET /api/media/music/streams":    true,
	"GET /api/greetings/voices":       true,
}

// viewActions change nothing although they aren't GETs: they try a rule or
// a number out.
var viewActions = map[string]bool{
	"POST /api/extensions/:ext/call-handling/try": true,
	"POST /api/routing/plan":                      true,
	"POST /api/routing-rules/test":                true,
	"POST /api/fax/policy/dry-run":                true,
}

// adminRule is what a request to a tenant route needs.
func adminRule(c *fiber.Ctx) (middleware.AdminRule, bool) {
	return ruleFor(c.Method(), c.Route().Path, c.Query("kind"))
}

func ruleFor(method, path, kind string) (middleware.AdminRule, bool) {
	path = strings.TrimRight(path, "/")
	if method == fiber.MethodHead {
		method = fiber.MethodGet
	}
	route := method + " " + path
	level := models.AccessManage
	if method == fiber.MethodGet || viewActions[route] {
		level = models.AccessView
	}
	// /recordings is two lists: recorded calls, and audio made for menus.
	// Without a kind the list, a record and its deletion are the audio;
	// everything else tries a recorded call first (call_recording_handlers.go).
	if rest, ok := strings.CutPrefix(path, "/api/recordings"); ok {
		plain := rest == "" || rest == "/:id"
		play := rest == "/:id/stream" || rest == "/:id/download"
		if plain && kind != "call" || play && kind == "library" {
			return middleware.AdminRule{Areas: []models.AdminArea{models.AreaAudio}, Level: level, Any: level == models.AccessView}, true
		}
	}
	if anyAdminRoutes[route] {
		return middleware.AdminRule{Any: true}, true
	}
	for p := path; strings.Count(p, "/") > 1; p = p[:strings.LastIndex(p, "/")] {
		if fullAdminRoutes[p] {
			return middleware.AdminRule{FullOnly: true}, true
		}
		if areas, ok := routeAreas[p]; ok {
			return middleware.AdminRule{Areas: areas, Level: level}, true
		}
	}
	return middleware.AdminRule{}, false
}
