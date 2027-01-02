package main

import (
	"callsign/config"
	"callsign/database"
	"callsign/handlers"
	"callsign/handlers/freeswitch"
	"callsign/models"
	"callsign/router"
	"callsign/services/alerts"
	"callsign/services/apikeys"
	"callsign/services/audio"
	"callsign/services/backup"
	"callsign/services/broadcast"
	"callsign/services/cdr"
	"callsign/services/certs"
	emailsvc "callsign/services/email"
	"callsign/services/emergency"
	"callsign/services/esl"
	"callsign/services/esl/modules/accountcode"
	"callsign/services/esl/modules/blf"
	"callsign/services/esl/modules/callcontrol"
	conferencemod "callsign/services/esl/modules/conference"
	faxmodule "callsign/services/esl/modules/fax"
	"callsign/services/esl/modules/featurecodes"
	"callsign/services/esl/modules/ivr"
	"callsign/services/esl/modules/queue"
	"callsign/services/esl/modules/voicemail"
	"callsign/services/esl/modules/wake"
	"callsign/services/esl/route"
	"callsign/services/events"
	"callsign/services/fax/emailfax"
	"callsign/services/fax/render"
	"callsign/services/livemedia"
	"callsign/services/logging"
	"callsign/services/logstream"
	"callsign/services/messaging"
	"callsign/services/moving"
	"callsign/services/numberlists"
	"callsign/services/oncall"
	"callsign/services/parking"
	"callsign/services/passon"
	"callsign/services/peer"
	"callsign/services/push"
	"callsign/services/queuecallback"
	"callsign/services/recordingstorage"
	"callsign/services/security"
	"callsign/services/servers"
	"callsign/services/speech"
	"callsign/services/tollguard"
	"callsign/services/transcription"
	"callsign/services/tts"
	"callsign/services/wakeup"
	"callsign/utils/egress"
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/fiorix/go-eventsocket/eventsocket"

	"github.com/joho/godotenv"
	log "github.com/sirupsen/logrus"
)

func main() {
	// Load environment variables first
	if err := godotenv.Load(); err != nil {
		log.Debug("No .env file found, using environment variables")
	}

	// Load configuration
	cfg := config.Load()
	if err := cfg.Validate(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	// callsign-api restore <archive>: put a system backup back, then exit.
	if restoreRequested() {
		os.Exit(restoreMain(cfg, os.Args[2:], os.Stdin, os.Stdout))
	}

	// callsign-api takeover-database: make the copy of the database that several
	// servers share the main one.
	if len(os.Args) > 1 && os.Args[1] == "takeover-database" {
		os.Exit(takeoverDatabaseMain(cfg, os.Args[2:], os.Stdin, os.Stdout))
	}

	// callsign-api takeover: make this standby the working server.
	if len(os.Args) > 1 && os.Args[1] == "takeover" {
		os.Exit(takeoverMain(cfg, os.Args[2:], os.Stdin, os.Stdout))
	}

	if _, err := apikeys.TrustedProxies(); err != nil {
		log.Errorf("TRUSTED_PROXIES: %v. No proxy is trusted, so everyone seems to come from the proxy's address", err)
	}

	// Private ranges tenant-configured URLs may still reach (validated above).
	egress.SetAllowedCIDRs(cfg.EgressAllowedCIDRs)

	// Initialize logging with Loki support
	logConfig := logging.Config{
		Level:  cfg.LogLevel,
		Format: cfg.LogFormat,
		Output: "stdout",
		Method: cfg.LogMethod,
		Loki: logging.LokiConfig{
			Enabled:  cfg.LokiEnabled,
			PushURL:  cfg.LokiPushURL,
			Username: cfg.LokiUsername,
			Password: cfg.LokiPassword,
			Job:      cfg.LokiJob,
		},
	}
	logManager := logging.NewLogManagerFromConfig(logConfig)
	// The latest lines, for the System Logs page.
	logLines := logstream.NewBuffer(5000)
	log.AddHook(logLines)
	defer logManager.Close()

	logManager.Info("STARTUP", "Starting CallSign API Server...", nil)

	// Initialize database connection
	db, err := models.InitDB(cfg)
	for said := ""; err != nil && cfg.Databases != nil; {
		// One of several: an admin makes the copy the main one.
		if err.Error() != said {
			said = err.Error()
			log.Errorf("Waiting for the database: %v", err)
		}
		time.Sleep(database.Every)
		if err = cfg.Databases.Look(context.Background()); err == nil {
			db, err = models.InitDB(cfg)
		}
	}
	if cfg.Databases != nil {
		log.Infof("The database is on %s", cfg.Databases.Current())
		go cfg.Databases.Watch(context.Background())
	}
	if err != nil {
		logManager.Error("STARTUP", "Failed to connect to database: "+err.Error(), nil)
		log.Fatalf("Failed to connect to database: %v", err)
	}

	// One server at a time works against a database. This waits, before anything
	// is changed, until it is this one.
	member := servers.New(db, servers.Name(cfg.ServerName))
	member.Databases = strings.Join(database.Split(cfg.DBHost), ",")
	if cfg.PeerAddress != "" {
		if err := pairUp(member, cfg); err != nil {
			log.Fatalf("The other server can't be reached or answered: %v", err)
		}
	}
	if cfg.ServerAddress != "" {
		if err := shareLoad(member, cfg); err != nil {
			log.Fatalf("The load can't be shared: %v", err)
		}
	}
	member.Tell = func(subject, body string) error {
		return servers.TellAdmins(db, systemEmail(emailsvc.New(handlers.SystemEmailConfig(db))), subject, body)
	}
	if err := member.Wait(context.Background(), cfg.ServerHost+":"+cfg.ServerPort); err != nil {
		log.Fatal(err)
	}
	go member.Keep(func(err error) {
		// Everything here assumes it is the only one: start again, and wait.
		log.Errorf("Stopping: %v", err)
		if errors.Is(err, servers.ErrReplaced) {
			// Signs out of carriers' trunks, which the other server uses now.
			if err := sendSwitch(cfg, "fsctl shutdown now restart"); err != nil {
				log.Errorf("FreeSWITCH couldn't be told (%v). Stop it: it may still take carriers' calls", err)
			}
		}
		os.Exit(1)
	})

	if member.TookOver() && switchRuns(cfg) {
		go restartSwitch(cfg)
	}

	// Run database migrations, one server after the other
	migrated, err := member.Alone(context.Background())
	if err != nil {
		log.Fatalf("Couldn't tell whether another server changes the database: %v", err)
	}
	if err := models.AutoMigrate(db); err != nil {
		logManager.Error("STARTUP", "Failed to run database migrations: "+err.Error(), nil)
		log.Fatalf("Failed to run database migrations: %v", err)
	}

	// All ESL modules share one outbound socket; generated dialplan points at it
	route.SetAddress(cfg.ESLOutboundAddr)
	if err := models.MigrateLegacyESLSockets(db); err != nil {
		logManager.Warn("STARTUP", "Failed to migrate legacy ESL socket dialplans: "+err.Error(), nil)
		log.Warnf("Failed to migrate legacy ESL socket dialplans: %v", err)
	}
	if err := models.MigrateVoicemailFeatureCodes(db); err != nil {
		logManager.Warn("STARTUP", "Failed to migrate voicemail feature codes: "+err.Error(), nil)
		log.Warnf("Failed to migrate voicemail feature codes: %v", err)
	}
	// *67 hides caller ID and *69 calls back, as on any North American
	// phone; call flows move to *28.
	if err := models.MigrateHotDeskFeatureCodes(db); err != nil {
		log.Errorf("Hot desk feature code migration failed: %v", err)
	}
	if err := models.MigrateDirectoryFeatureCode(db); err != nil {
		log.Errorf("Directory feature code migration failed: %v", err)
	}
	if err := models.MigrateQueueToggleFeatureCode(db); err != nil {
		log.Errorf("Queue agent toggle feature code migration failed: %v", err)
	}
	if err := models.MigrateAudioTestFeatureCodes(db); err != nil {
		log.Errorf("Audio test feature code migration failed: %v", err)
	}
	if err := models.MigrateRecordCallFeatureCode(db); err != nil {
		log.Errorf("Record during a call feature code migration failed: %v", err)
	}
	if err := models.MigrateFollowMeFeatureCodes(db); err != nil {
		log.Errorf("Follow me feature code migration failed: %v", err)
	}
	if err := models.MigrateMonitorFeatureCodes(db); err != nil {
		log.Errorf("Monitor feature code migration failed: %v", err)
	}
	if err := models.MigrateCallerIDFeatureCodes(db); err != nil {
		log.Errorf("Caller ID feature code migration failed: %v", err)
	}
	if err := models.MigrateFeatureCodeFunctions(db); err != nil {
		logManager.Warn("STARTUP", "Failed to migrate feature codes: "+err.Error(), nil)
		log.Warnf("Failed to migrate feature codes: %v", err)
	}
	models.MigrateDestinationTargets(db)
	if err := models.SyncNumbers(db); err != nil {
		log.Errorf("The list of phone numbers couldn't be brought up to date: %v", err)
	}
	if err := models.MigrateInheritedSettings(db); err != nil {
		log.Warnf("Failed to migrate inherited settings: %v", err)
	}
	if err := models.SeparateReusedMailboxes(db); err != nil {
		log.Errorf("Mailboxes of reused numbers weren't repaired: %v", err)
	}
	// One IVR engine: stored key-list menus become flows.
	if err := models.DisableSingleDomainSettings(db); err != nil {
		log.Errorf("SIP profile migration failed: %v", err)
	}
	if err := models.MigrateIVRMenusToFlows(db); err != nil {
		log.Errorf("IVR menu migration failed: %v", err)
	}

	if err := models.KeepTenantCountries(db); err != nil {
		log.Errorf("Tenants' countries weren't written down: %v", err)
	}
	if err := models.SealStoredTenantSettings(db); err != nil {
		log.Errorf("Passwords in tenants' settings weren't encrypted: %v", err)
	}
	if err := models.LoadCountries(db); err != nil {
		log.Errorf("Only the built-in countries and emergency numbers are in use: %v", err)
	}
	if err := models.SetDefaultCountry(cfg.DefaultCountry); err != nil {
		log.Errorf("DEFAULT_COUNTRY: %v; using %s", err, models.DefaultCountry)
	}

	// Run database seeds (creates default admin if no users exist)
	if err := models.RunSeeds(db); err != nil {
		logManager.Error("STARTUP", "Failed to run database seeds: "+err.Error(), nil)
		log.Fatalf("Failed to run database seeds: %v", err)
	}
	// Outbound routes get call classes (local, domestic, international,
	// emergency) that extension permissions are checked against.
	if err := models.ClassifyOutboundRoutes(db); err != nil {
		log.Errorf("Outbound route class migration failed: %v", err)
	}
	if err := models.MigrateClassesOfService(db); err != nil {
		log.Errorf("Class of service migration failed: %v", err)
	}
	// Dialled numbers are translated to E.164 (models.Country), so routes
	// written for 1+ and 011 dialling move to +1 and +.
	// Call records: "+" stored as a space, and FreeSWITCH leg directions.
	if err := models.RepairCallRecords(db); err != nil {
		log.Errorf("Call record repair failed: %v", err)
	}
	if err := models.FillAnsweredBy(db); err != nil {
		log.Errorf("Who answered older calls wasn't filled in: %v", err)
	}
	if err := models.RoutesToE164(db); err != nil {
		log.Errorf("Outbound route E.164 migration failed: %v", err)
	}
	audio.Command = cfg.FFmpegPath
	if err := models.MoveGreetingsToRecordings(db); err != nil {
		log.Errorf("Greetings made from text weren't moved to the recordings: %v", err)
	}
	if err := models.ApplyReplacedPrompts(); err != nil {
		log.Errorf("Replaced prompts weren't put in place: %v", err)
	}
	if err := models.ShareTrunksOfGlobalRules(db); err != nil {
		log.Errorf("Shared trunk migration failed: %v", err)
	}

	// Seed default SIP profiles (internal, external) from built-in FusionPBX-style defaults
	// if they don't already exist in the database. No disk import — DB is source of truth.
	if err := models.EnsureDefaultProfiles(db); err != nil {
		logManager.Warn("STARTUP", "Failed to seed default SIP profiles: "+err.Error(), nil)
		log.Warnf("Failed to seed default SIP profiles: %v", err)
	}

	if err := member.Adopt(); err != nil {
		log.Fatalf("The tenants couldn't be put on this server: %v", err)
	}
	migrated()

	// Sync DB profiles to disk (sofia.conf loads profiles via X-PRE-PROCESS from sip_profiles/*.xml)
	profileSyncer := freeswitch.NewProfileSyncer(cfg.SIPProfilesPath, db)
	if err := profileSyncer.SyncProfilesToFiles(); err != nil {
		logManager.Warn("STARTUP", "Failed to sync SIP profiles to disk: "+err.Error(), nil)
		log.Warnf("Failed to sync SIP profiles to disk: %v", err)
	}

	// Initialize ESL Manager
	eslManager := esl.NewManager(cfg, db)

	// Register ESL modules — these handle incoming calls from FreeSWITCH
	// via one shared outbound ESL socket (ESL_OUTBOUND_ADDR). The dialplan sets
	// callsign_app=<module name> to pick the module.
	eslManager.RegisterModule(callcontrol.New())
	eslManager.RegisterModule(voicemail.New())
	eslManager.RegisterModule(queue.New())
	ivrService := ivr.New()
	eslManager.RegisterModule(ivrService)

	// Conference & feature codes modules need DB access for live-control APIs
	confService := conferencemod.New(db)
	eslManager.RegisterModule(confService)
	eslManager.RegisterModule(featurecodes.New(db))
	eslManager.RegisterModule(accountcode.New())
	faxService := faxmodule.New()
	eslManager.RegisterModule(faxService)
	pushes := push.New(db, cfg.PublicURL)
	wakes := wake.New(pushes)
	eslManager.RegisterModule(wakes)

	// Initialize BLF/Presence service — handles PRESENCE_PROBE events from FreeSWITCH
	// to update BLF lamp states (DND, forward, voicemail, call flow, agent, extension presence)
	blfService := blf.New(db)

	// IP sentry: bans source IPs after repeated SIP auth failures / scanner
	// calls, fed by FreeSWITCH events below
	sentry, err := security.New(db, security.ConfigFrom(cfg))
	if err != nil {
		logManager.Error("SECURITY", "IP sentry disabled: "+err.Error(), nil)
		log.Errorf("IP sentry disabled: %v", err)
	} else if sentry != nil {
		sentry.Start()
		defer sentry.Stop()
	}

	// Live media streams (live transcription), started over ESL
	liveMedia := livemedia.New(livemedia.Config{
		DB:        db,
		ESL:       eslAPI{eslManager},
		URL:       cfg.LiveMediaURL,
		ServerMax: cfg.LiveMaxStreams,
		Available: eslManager.LiveMediaAvailable,
	})

	// The website's certificate, for phones that connect over TLS. The proxy's
	// folder is only there in the standard install.
	if host := certs.Host(cfg.PublicURL); host != "" {
		if _, err := os.Stat(cfg.ProxyDataPath); err == nil {
			sharer := &certs.Sharer{Host: host, From: cfg.ProxyDataPath, To: "/etc/freeswitch/tls", Now: time.Now, Reload: func() error {
				out, err := eslAPI{eslManager}.API("reloadcert")
				if err == nil && !strings.HasPrefix(strings.TrimSpace(out), "+OK") {
					err = errors.New(strings.TrimSpace(out))
				}
				return err
			}}
			go sharer.Run(context.Background())
		}
	}

	// Start ESL manager (connects to FreeSWITCH, inits + starts all modules)
	go func() {
		if err := eslManager.Start(); err != nil {
			logManager.Error("ESL", "Failed to start ESL manager: "+err.Error(), nil)
			log.Errorf("Failed to start ESL manager: %v", err)
		} else {
			logManager.Info("ESL", "ESL manager started successfully", nil)

			// Wire BLF service to handle PRESENCE_PROBE events from the ESL event processor
			eslManager.Processor.On("PRESENCE_PROBE", func(event *eventsocket.Event, session *esl.CallSession) {
				if eslManager.Client != nil {
					conn := eslManager.Client.Conn()
					if conn != nil {
						blfService.HandlePresenceProbe(conn, event)
					}
				}
			})

			// Feed the IP sentry
			if sentry != nil {
				if err := eslManager.SubscribeEvents(security.ESLEvents...); err != nil {
					log.Debugf("Sentry ESL subscribe deferred until connected: %v", err)
				}
				eslManager.Processor.On("CUSTOM", func(event *eventsocket.Event, _ *esl.CallSession) {
					switch event.Get("Event-Subclass") {
					case "sofia::register_failure":
						sentry.HandleRegisterFailure(event.Get)
					case "sofia::register":
						sentry.HandleRegister(event.Get)
					}
				})
				eslManager.Processor.On("CHANNEL_HANGUP_COMPLETE", func(event *eventsocket.Event, _ *esl.CallSession) {
					sentry.HandleHangup(event.Get)
				})
			}

			// Live media: the module's events, hangups, and restarting
			// streams after either side restarts.
			if err := eslManager.SubscribeEvents("CUSTOM", "mod_ws_bridge::connect", "mod_ws_bridge::disconnect", "mod_ws_bridge::error"); err != nil {
				log.Debugf("Live media ESL subscribe deferred until connected: %v", err)
			}
			eslManager.Processor.On("CUSTOM", func(event *eventsocket.Event, _ *esl.CallSession) {
				if sub := event.Get("Event-Subclass"); strings.HasPrefix(sub, "mod_ws_bridge::") {
					liveMedia.Event(sub, event.Get("Unique-Id"), event.Body)
				}
			})
			eslManager.Processor.On("CHANNEL_HANGUP_COMPLETE", func(event *eventsocket.Event, _ *esl.CallSession) {
				liveMedia.Hangup(event.Get("Unique-Id"))
			})
			// Automatic live transcription starts when a call connects. Off
			// the event loop: it reads settings and asks FreeSWITCH.
			eslManager.Processor.On("CHANNEL_BRIDGE", func(event *eventsocket.Event, _ *esl.CallSession) {
				go liveMedia.Bridged(event.Get)
			})
			eslManager.AddConnectHook(liveMedia.Recover)

			// A phone that restarts at its extension's limit gets its place back.
			if err := eslManager.SubscribeEvents("CUSTOM", handlers.RegisterAttempt); err != nil {
				log.Debugf("Sign-in ESL subscribe deferred until connected: %v", err)
			}
			signIns := &handlers.Handler{DB: db}
			signIns.SetESLManager(eslManager)
			eslManager.Processor.On("CUSTOM", func(event *eventsocket.Event, _ *esl.CallSession) {
				if event.Get("Event-Subclass") == handlers.RegisterAttempt {
					go signIns.PhoneRefused(event.Get)
				}
			})

			// Parked calls: the switch says who is in which slot.
			if err := eslManager.SubscribeEvents("CUSTOM", parking.Subclass); err != nil {
				log.Debugf("Parking ESL subscribe deferred until connected: %v", err)
			}
			parked := parking.New(db, eslManager)
			eslManager.Processor.On("CUSTOM", func(event *eventsocket.Event, _ *esl.CallSession) {
				if event.Get("Event-Subclass") == parking.Subclass {
					parked.Event(event.Get)
				}
			})
			go parked.Run(context.Background())
		}
	}()
	defer eslManager.Stop()

	// The old provider keys become system profiles that speak, once.
	if made := speech.SeedFromEnv(db, map[string]string{
		models.SpeechFormatElevenLabs: cfg.ElevenLabsAPIKey, models.SpeechFormatOpenAI: cfg.OpenAIAPIKey,
	}); len(made) > 0 {
		logManager.Info("STARTUP", "Speech provider profiles made from the environment's keys: "+strings.Join(made, ", "), nil)
	}

	// Initialize TTS caching service
	ttsService, err := tts.NewService(cfg, db)
	if err != nil {
		logManager.Warn("STARTUP", "Text is only spoken in the built-in voice: "+err.Error(), nil)
		log.Warnf("Text is only spoken in the built-in voice: %v", err)
	} else {
		eslManager.TTS = ttsService
		go ttsService.Run(context.Background())
	}

	// Initialize email service for voicemail notifications
	emailCfg := handlers.SystemEmailConfig(db)
	// Always created: tenant mail (voicemail, missed calls) uses the global
	// server when it is configured, else the tenant's own SMTP if enabled.
	emailService := emailsvc.New(emailCfg)
	eslManager.SetEmailService(emailService)
	if emailCfg.Enabled {
		logManager.Info("STARTUP", "Email service initialized (SMTP: "+emailCfg.SMTPHost+")", nil)
	} else {
		logManager.Info("STARTUP", "No system email server (Global Settings, or SMTP_HOST + SMTP_FROM_ADDRESS); tenants with their own SMTP enabled can still send", nil)
	}

	// Initialize ClickHouse CDR storage
	chClient := cdr.NewClickHouseClient(cfg)
	if err := chClient.Connect(); err != nil {
		logManager.Warn("STARTUP", "ClickHouse connect failed (CDR sync disabled): "+err.Error(), nil)
		log.Warnf("ClickHouse connect failed: %v", err)
	} else if chClient.IsEnabled() {
		logManager.Info("STARTUP", "ClickHouse connected — CDR sync enabled", nil)

		// Start periodic PG → ClickHouse sync (every 5 minutes)
		syncJob := cdr.NewSyncJob(db, chClient)
		syncJob.Active = member.Leading
		syncJob.StartPeriodicSync(5 * time.Minute)

		// Start daily PG cleanup (remove synced records older than 90 days)
		go func() {
			ticker := time.NewTicker(24 * time.Hour)
			defer ticker.Stop()
			for range ticker.C {
				if !member.Leading() {
					continue
				}
				if err := syncJob.CleanupOldRecords(90); err != nil {
					log.Errorf("CDR cleanup failed: %v", err)
				}
			}
		}()
	}
	defer chClient.Close()

	// Call recordings past their tenant's retention are deleted hourly.
	go func() {
		purge := func() {
			n, err := models.PurgeExpiredRecordings(db, models.CallRecordingsRoot, time.Now(), 500)
			if err != nil {
				log.Errorf("Recording retention: %v", err)
			} else if n > 0 {
				log.Infof("Recording retention: deleted %d expired recordings", n)
			}
			if !member.Leading() {
				return
			}
			// Live transcripts of calls with no recording keep as long.
			if n, err := models.PurgeExpiredLiveTranscripts(db, time.Now()); err != nil {
				log.Errorf("Live transcript retention: %v", err)
			} else if n > 0 {
				log.Infof("Live transcript retention: deleted %d expired live transcripts", n)
			}
			// Sign-in sessions are listed for 30 days after they end.
			if n, err := models.PurgeEndedSessions(db, time.Now()); err != nil {
				log.Errorf("Session retention: %v", err)
			} else if n > 0 {
				log.Infof("Session retention: deleted %d ended sign-in sessions", n)
			}
			// Single sign-ins never finished (abandoned at the provider).
			if _, err := models.PurgeSSOSignIns(db, time.Now()); err != nil {
				log.Errorf("SSO sign-in retention: %v", err)
			}
		}
		purge()
		for range time.Tick(time.Hour) {
			purge()
		}
	}()

	// Initialize router with ESL manager reference
	r := router.NewRouter(db, cfg)
	if cfg.ServerAddress != "" {
		r.Share(&passon.Sender{DB: db, Servers: member}, member.Changed)
	}
	// IVR "Send SMS" steps send through the tenant's messaging providers.
	ivrService.SetMessagingManager(r.MsgManager)
	r.Init()
	r.Handler.SetESLManager(eslManager)
	r.Handler.SetLiveMedia(liveMedia)
	// Each speaker's audio, cut at pauses, to the tenant's speech profile;
	// the lines go to the operator panel of those who may see the call.
	captions := r.Handler.LiveCaptions()
	live := transcription.NewLive(db, captions)
	live.Speakers = captions.Speakers
	liveMedia.SetConsumer(live)
	r.Handler.SetLogManager(logManager)
	switchLog := &logstream.Switch{Addr: net.JoinHostPort(cfg.FreeSwitchHost, strconv.Itoa(cfg.FreeSwitchPort)), Password: cfg.FreeSwitchPassword, Buffer: logLines}
	r.Handler.SetConsole(handlers.NewConsole(logLines, switchLog))
	r.Handler.SetClickHouse(chClient)
	r.Handler.WarnTenantDialplans()
	r.Handler.StopMakingRecordings()
	go r.Handler.CompleteMusic()
	r.Handler.SetEmailService(emailService)
	if r.Handler.MsgManager != nil {
		r.Handler.MsgManager.Email = emailService // inbound texts to email
	}
	r.Handler.SetSentry(sentry)
	if sentry != nil {
		sentry.SetTenantTrunk(r.Handler.Trunks.OnlyTenants)
		sentry.SetRegistered(r.Handler.RegisteredFrom)
	}

	// Wire the conference service into its handler
	r.SetConferenceService(confService)

	// Wire WebSocket hub to ESL manager for real-time event broadcasting
	// (call events, voicemail MWI, conference join/leave, queue events)
	eslManager.SetWSHub(r.WSHub)

	// Recording storage: admins are told before it's full, and outbound calls
	// follow when it fills up or has room again.
	storage := &recordingstorage.Watcher{DB: db, Changed: r.FSHandler.Cache.Flush,
		SendEmail: func(settings, to, subject, body string) error {
			svc := emailService.ForTenant(settings)
			if svc == nil {
				return errors.New("no email server is set up")
			}
			return svc.Send(to, subject, body, "")
		}}
	go func() {
		storage.Check()
		for range time.Tick(time.Minute) {
			storage.Check()
		}
	}()

	// System admins are told when a server or a copy is in trouble.
	serverAlerts := &servers.Alerts{DB: db, Set: cfg.Databases, URL: cfg.PublicURL, Send: systemEmail(emailService)}
	go func() {
		for range time.Tick(time.Minute) {
			if member.Leading() {
				serverAlerts.Check(context.Background())
			}
		}
	}()

	// Emergency calls: the tenant's people are told as the call starts, or
	// from its call record if the live event was missed.
	sos := emergency.New(db, emailService, r.MsgManager)
	sos.Recorded = r.FSHandler.Cache.Flush
	r.Handler.Emergency = sos
	r.Handler.Push, r.Handler.Wake = pushes, wakes
	eslManager.OnEmergency = func(tenantID uint, callID, number, from string, at time.Time) {
		sos.Raise(emergency.Call{TenantID: tenantID, CallID: callID, Number: number, Extension: from, At: at})
	}
	r.FSHandler.OnEmergency = func(rec *models.CallRecord) {
		from, ended := rec.Extension, time.Now()
		if from == "" {
			from = rec.CallerIDNumber
		}
		if rec.EndTime != nil {
			ended = *rec.EndTime
		}
		sos.FromRecord(emergency.Call{TenantID: rec.TenantID, CallID: rec.UUID.String(), Number: rec.DestinationNumber, Extension: from, At: rec.StartTime}, ended)
	}

	// Callers nobody answered get a text, where their number says so.
	r.FSHandler.OnMissed = r.Handler.TextMissedCaller

	// Calls through carriers are counted, and admins told of limits reached.
	guard := &tollguard.Guard{DB: db, Server: member.Name(), API: eslManager.API, Email: sos.SendEmail, URL: cfg.PublicURL,
		System: func(subject, body string) error {
			return servers.TellAdmins(db, systemEmail(emailService), subject, body)
		}}
	eslManager.OnOutsideLeg = guard.Leg

	// Admins are told of long waits in queues, trunks that stop working and
	// addresses banned for attacks.
	watch := &alerts.Watcher{DB: db, API: eslManager.API, Leading: member.Leading, Email: sos.SendEmail, System: systemEmail(emailService), URL: cfg.PublicURL,
		Admins:  func() ([]string, error) { return servers.AdminEmails(db) },
		Problem: func(id uint) string { problem, _ := r.Handler.Trunks.Problem(id); return problem }}
	eslManager.OnTrunkLeg = watch.Leg

	// Email to fax: fax boxes' mailboxes are checked every minute.
	stopMail := make(chan struct{})
	go (&emailfax.Poller{DB: db, Mailer: emailService, Render: render.New()}).Run(stopMail)

	// System backups. They start at the end, nightly at the hour set on the
	// Backups page.
	backups := backup.New(db, cfg)
	r.Handler.Backups = backups

	// Wake-up calls: due calls are rung every few seconds.
	go (&wakeup.Scheduler{DB: db, Dialer: eslManager}).Run(stopMail)
	// People's statuses end at the time they chose.
	go r.Handler.EndStatuses(stopMail)
	go broadcast.New(db, eslManager).Run(stopMail)
	go guard.Run(stopMail)
	go watch.Run(stopMail)
	// People on call are told about new voice messages.
	go (&oncall.Worker{DB: db, Dialer: eslManager, SendEmail: sos.SendEmail, Lamp: eslManager.SendMWI,
		SendText: func(tenantID uint, from, to, body string) error {
			return r.MsgManager.Send(messaging.Outbound{TenantID: tenantID, From: from, To: to, Body: body})
		}}).Run(stopMail)
	// Callers who asked their queue to ring them back.
	go queuecallback.New(db, eslManager).Run(stopMail)
	// Tenants' own trunks: their addresses, and the switch having them.
	go r.Handler.Trunks.Run(stopMail)
	// Number lists that come from an address.
	go (&numberlists.Worker{DB: db, Active: member.Leading, Changed: func() {
		r.Handler.RoutingChanged()
		member.Changed()
	}}).Run(stopMail)
	go switchLog.Run(stopMail)

	// Event webhooks: the outbox is fanned out and delivered every few seconds.
	eventsCtx, stopEvents := context.WithCancel(context.Background())
	defer stopEvents()
	delivery := events.NewWorker(db)
	delivery.Active = member.Leading
	delivery.Start(eventsCtx)
	pushes.Active = member.Leading
	go pushes.Run(eventsCtx)

	// Transcription: voicemail (and later recordings) sent to the speech provider.
	transcription.NewWorker(db, cfg.PublicURL).Start(eventsCtx)

	if cfg.ServerAddress != "" {
		here := r.Handler.TenantsHere()
		// Even a server that keeps no copies may still have some.
		kept := &peer.Copies{Dir: cfg.CopiesPath, Tenants: here, Free: backup.FreeBytes}
		for _, root := range backups.Roots {
			kept.Roots = append(kept.Roots, peer.Root{Name: root.Name, Path: root.Path})
		}
		r.Handler.Moves = &moving.Mover{DB: db, Me: member.Name(), Reach: moving.Reaching(member.LinkTo, here, backup.FreeBytes, kept),
			Arrived: r.Handler.TenantArrived, Files: r.Handler.TenantFilesCame}
		copying := &moving.Copying{DB: db, Me: member.Name(), Link: member.LinkTo, Here: here, Free: backup.FreeBytes, Copies: kept, Mover: r.Handler.Moves}
		kept.Keeps, r.Handler.Moves.Copies, backups.Copies = copying.Keeps, copying, kept.Paths
		member.SetTenants(here, kept)
		r.Handler.Moves.Run(eventsCtx)
		go copying.Run(eventsCtx)
		go member.Calls(eventsCtx, eslManager.API, cfg.ServerSIP, func() {
			if err := r.Handler.Trunks.Sync(); err != nil {
				log.WithError(err).Warn("The other servers' addresses aren't in the access list yet")
			}
			r.Handler.Sentry.Reload()
		})
		go member.Follow(eventsCtx, r.Handler.Refresh, r.Handler.CopyShared)
	}
	go backups.Schedule(stopMail)

	// Graceful shutdown handling
	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-quit
		logManager.Info("SHUTDOWN", "Server shutting down...", nil)
		close(stopMail) // no new faxes from email
		// Faxes in progress can't resume after a restart: let them end
		// first (FAX_DRAIN_SECONDS; the container's stop grace period has
		// to be longer).
		if n := faxService.InFlight(); n > 0 {
			logManager.Info("SHUTDOWN", "Waiting for "+faxCount(n)+" to finish", nil)
		}
		if left := faxService.Drain(time.Duration(faxDrainSeconds()) * time.Second); left > 0 {
			logManager.Warn("SHUTDOWN", "Stopping with "+faxCount(left)+" still in progress", nil)
		}
		eslManager.Stop()
		chClient.Close()
		member.Release()
		logManager.Close() // Ensure logs are flushed to Loki
		os.Exit(0)
	}()

	// Start server
	addr := cfg.ServerHost + ":" + cfg.ServerPort
	logManager.Info("STARTUP", "Server listening on "+addr, map[string]interface{}{
		"host": cfg.ServerHost,
		"port": cfg.ServerPort,
	})
	r.Listen(addr)
}

// faxDrainSeconds is how long shutdown waits for faxes in progress
// (FAX_DRAIN_SECONDS, default 120; 0 doesn't wait).
func faxDrainSeconds() int {
	if n, err := strconv.Atoi(os.Getenv("FAX_DRAIN_SECONDS")); err == nil && n >= 0 {
		return n
	}
	return 120
}

func faxCount(n int) string {
	if n == 1 {
		return "1 fax"
	}
	return strconv.Itoa(n) + " faxes"
}

// eslAPI sends API commands through the ESL manager's client, which exists
// only once the manager has started.
type eslAPI struct{ m *esl.Manager }

func (e eslAPI) API(cmd string) (string, error) {
	if e.m.Client == nil || !e.m.Client.IsConnected() {
		return "", fmt.Errorf("FreeSWITCH isn't connected")
	}
	return e.m.Client.API(cmd)
}

// systemEmail sends through svc, and says so when no server is set up.
func systemEmail(svc *emailsvc.Service) func(to, subject, body string) error {
	return func(to, subject, body string) error {
		if !svc.IsEnabled() {
			return servers.ErrNoEmail
		}
		return svc.Send(to, subject, body, "")
	}
}
