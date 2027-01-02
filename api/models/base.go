package models

import (
	"callsign/config"
	"context"
	"fmt"

	log "github.com/sirupsen/logrus"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// FindDatabase looks which of several databases is the main one, when
// POSTGRES_HOST lists more than one.
func FindDatabase(cfg *config.Config) error {
	if cfg.Databases != nil && cfg.Databases.Current() != "" {
		return nil
	}
	set, err := cfg.OpenDatabases()
	if err != nil || set == nil {
		return err
	}
	cfg.Databases = set
	return set.Find(context.Background())
}

// InitDB initializes the database connection
func InitDB(cfg *config.Config) (*gorm.DB, error) {
	if err := FindDatabase(cfg); err != nil {
		return nil, err
	}
	if cfg.Databases != nil {
		pool, err := cfg.Databases.Open()
		if err != nil {
			return nil, err
		}
		return gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{
			Logger: logger.Default.LogMode(logger.Info),
		})
	}
	dsn := fmt.Sprintf(
		"host=%s port=%s user=%s password=%s dbname=%s sslmode=%s",
		cfg.DBHost,
		cfg.DBPort,
		cfg.DBUser,
		cfg.DBPassword,
		cfg.DBName,
		cfg.DBSSLMode,
	)

	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Info),
	})
	if err != nil {
		return nil, fmt.Errorf("failed to connect to database: %w", err)
	}

	log.Info("Database connection established")
	return db, nil
}

// AutoMigrate runs database migrations for all models
func AutoMigrate(db *gorm.DB) error {
	log.Info("Running database migrations...")

	// Pre-migration: Handle special column type conversions
	// that GORM can't auto-migrate (e.g., text[] -> jsonb)
	if err := runPreMigrations(db); err != nil {
		log.Warnf("Pre-migration step failed (may be expected on fresh install): %v", err)
	}

	err := db.AutoMigrate(
		// Core models
		&User{},
		&PermissionGroup{},
		&Tenant{},
		&TenantProfile{},
		&ModuleState{},
		&SettingValue{},
		&AppMigration{},

		// Extension/Directory models
		&Extension{},
		&ExtensionSetting{},
		&ExtensionProfile{},
		&ClassOfService{},

		// SIP/Sofia models
		&SIPProfile{},
		&SIPProfileSetting{},
		&SIPProfileDomain{},
		&SofiaGlobalSetting{},
		&Gateway{},
		&ACL{},
		&ACLNode{},

		// Dialplan models
		&Dialplan{},
		&DialplanDetail{},
		&Destination{},

		// Voicemail models
		&VoicemailBox{},
		&VoicemailMessage{},
		&VoicemailEmail{},
		&OnCallList{},
		&OnCallAlert{},

		// Queue models
		&Queue{},
		&QueueAgent{},

		// Conference models
		&Conference{},
		&ConferenceMember{},
		&ConferenceSession{},
		&ConferenceParticipant{},

		// Ring group models
		&RingGroup{},
		&RingGroupDestination{},

		// Feature codes & Presence
		&FeatureCode{},
		&ParkSlot{},
		&ExtensionPresence{},

		// IVR & Routing
		&IVRMenu{},
		&IVRMenuOption{},
		&TimeCondition{},
		&HolidayList{},
		&CallFlow{},
		&Recording{},
		&Contact{},

		// SMS & Chatplan - Conversation MUST come before Message
		&Conversation{},
		&Message{},
		&MessageMedia{},
		&MessagingProvider{},
		&SpeechProfile{},
		&AIJob{},
		&SpeechUsage{},
		&SpokenByProvider{},
		&LiveStream{},
		&LLMProfile{},
		&TranscriptSummary{},
		&SummaryTemplate{},
		&MessagingNumber{},
		&Chatplan{},
		&AudioPhrase{},
		&PushSubscription{},
		&PushKey{},
		&Sound{},
		&DefaultOutboundRoute{},
		&RoutingGrant{},
		&NumberList{},
		&NumberListEntry{},
		&AccountCode{},
		&AccountCodeCheck{},
		&EmergencyRoute{},
		&CustomCountry{},

		// Unified Chat System
		&ChatRoom{},
		&ChatRoomMember{},
		&ChatQueue{},
		&ChatQueueAgent{},
		&ChatThread{},
		&ChatMessage{},
		&ChatThreadRead{},
		&ChatAttachment{},
		&ContactWebhook{},
		&ChatReadReceipt{},

		// Audit & CDR
		&AuditLog{},
		&CallRecord{},
		&CallEvent{},
		&LastCaller{},
		&BannedIP{},
		&PageGroup{},
		&PageGroupDestination{},

		// Provisioning
		&ProvisioningTemplate{},
		&ProvisioningVariable{},

		// Device Management
		&Device{},
		&DeviceLine{},
		&DeviceTemplate{},
		&DeviceTemplateSource{},
		&DeviceManufacturer{},
		&DeviceProfile{},
		&Firmware{},
		&ClientRegistration{},

		// Call Recording & Transcription
		&CallRecording{},
		&Transcription{},
		&TranscriptionSegment{},
		&TranscriptionConfig{},
		&RecordingConfig{},
		&MediaFile{},

		// AI Greeting Scripts
		&GreetingScript{},

		// Speed Dials
		&SpeedDialGroup{},

		// Call Handling Rules
		&CallHandlingRule{},

		// Fax
		&FaxBox{},
		&FaxEndpoint{},
		&FaxJob{},
		&FaxAttempt{},
		&FaxPrepared{},
		&FaxPolicyRule{},
		&FaxDelivery{},
		&FaxPairState{},
		&FaxNumberHealth{},
		&FaxPageResult{},
		&FaxNotificationLog{},
		&FaxMailbox{},
		&APIKey{},
		&APIIdempotency{},

		// E911 Locations
		&Location{},
		&Site{},

		// Used by handlers and services but previously never migrated
		&CallBlock{},
		&ProviderBlock{},
		&CallLimit{},
		&CallResult{},
		&TextReply{},
		&CallNote{},
		&ProviderCallLimit{},
		&OutsideCall{},
		&CallLimitHit{},
		&WakeupCall{},
		&CallRequest{},
		&MissedCallRecord{},
		&EmailTemplate{},
		&QueueCallback{},
		&QueueVisit{},
		&QueueSkill{},
		&QueueSkillAgent{},
		&CallSurvey{},
		&TTSVoice{},
		&TTSConfig{},
		&TTSAudioFile{},
		&SystemPhrase{},

		// System Number Management
		&NumberGroup{},
		&SystemNumber{},
		&OutboundRoutingRule{},

		// Call Broadcast
		&BroadcastCampaign{},
		&BroadcastRecipient{},
		&BroadcastOptOut{},

		// Bridges
		&Bridge{},

		// SMS Number Assignments & Message Queue
		&SMSNumberAssignment{},
		&MessageQueueItem{},
		&InboundReceipt{},
		&MessageStatusPending{},
		&MessageEvent{},
		&MessagingOptOut{},
		&MessagingAutoReply{},
		&MessagingSettings{},
		&BackupSettings{},
		&SystemEmailSettings{},
		&Backup{},
		&TenantExport{},
		&TenantImport{},
		&TenantMove{},
		&TenantCopy{},
		&ServerAlert{},
		&Alert{},
		&BellSeen{},
		&MessagingConnectorLog{},
		&Connector{},
		&EventSubscription{},
		&EventOutbox{},
		&EmergencyAlerts{},
		&EmergencyCall{},
		&EventDelivery{},
		&MediaTranscodeJob{},

		// Password Reset
		&PasswordResetToken{},

		// Sign-in sessions
		&AuthSession{},
		&MFAFactor{},
		&MFARecoveryCode{},
		&IdentityProvider{},
		&UserIdentity{},
		&SSOSignIn{},
		&PersonalContact{},
	)
	if err != nil {
		return fmt.Errorf("failed to run migrations: %w", err)
	}
	// Call recordings used to start "pending" for a transcript that never
	// came. Nothing writes "pending" now, so this runs once in effect.
	db.Exec("UPDATE call_recordings SET transcription_status = '' WHERE transcription_status = 'pending'")
	if err := MigrateDeviceMACIndex(db); err != nil {
		return fmt.Errorf("device MAC index: %w", err)
	}
	if err := MigrateLiveNames(db); err != nil {
		return fmt.Errorf("names of deleted records: %w", err)
	}
	if err := MigrateLocalWebSocket(db); err != nil {
		return err
	}
	if err := MigrateSeveralPhones(db); err != nil {
		return fmt.Errorf("several phones per extension: %w", err)
	}
	if err := MigrateCandidateACL(db); err != nil {
		return fmt.Errorf("SIP candidate ACL: %w", err)
	}
	if err := MigrateLocalExtensionDialplan(db); err != nil {
		return fmt.Errorf("local extension dialplan: %w", err)
	}
	if err := RepairTenantDomains(db); err != nil {
		return fmt.Errorf("tenants' earlier domains: %w", err)
	}
	if err := MigrateDeviceProfileAudio(db); err != nil {
		return fmt.Errorf("device profile audio: %w", err)
	}
	// A call with no audio could store a MOS of NaN, which no JSON reply
	// can carry. Postgres keeps NaN (and counts it equal to itself).
	if db.Dialector.Name() == "postgres" {
		if err := RunOnce(db, "cdr_mos_nan_v1", func(tx *gorm.DB) error {
			return tx.Exec("UPDATE call_records SET mos = 0 WHERE mos = 'NaN'::float8").Error
		}); err != nil {
			return fmt.Errorf("call record MOS: %w", err)
		}
	}

	log.Info("Database migrations completed")
	return nil
}

// runPreMigrations handles column type conversions that GORM can't auto-migrate
func runPreMigrations(db *gorm.DB) error {
	// Check if holiday_lists table exists and has dates column as text[]
	var columnType string
	result := db.Raw(`
		SELECT data_type 
		FROM information_schema.columns 
		WHERE table_name = 'holiday_lists' AND column_name = 'dates'
	`).Scan(&columnType)

	if result.Error != nil || columnType == "" {
		// Table or column doesn't exist yet, skip pre-migration
		return nil
	}

	// If the column is still ARRAY type, convert it to JSONB
	if columnType == "ARRAY" {
		log.Info("Converting holiday_lists.dates from text[] to jsonb...")

		// Convert text[] to jsonb by wrapping each date in a JSON object
		// Old format: ['2024-12-25', '2024-01-01']
		// New format: [{"date": "2024-12-25", "name": ""}, {"date": "2024-01-01", "name": ""}]
		err := db.Exec(`
			ALTER TABLE holiday_lists 
			ALTER COLUMN dates TYPE JSONB 
			USING (
				SELECT COALESCE(
					jsonb_agg(jsonb_build_object('date', elem, 'name', '')),
					'[]'::jsonb
				)
				FROM unnest(dates) AS elem
			)
		`).Error

		if err != nil {
			// Try simpler approach - just drop the column if conversion fails
			log.Warnf("Complex conversion failed, trying simple approach: %v", err)
			err = db.Exec(`ALTER TABLE holiday_lists DROP COLUMN IF EXISTS dates`).Error
			if err != nil {
				return err
			}
			// GORM will recreate the column with correct type
		}

		log.Info("holiday_lists.dates conversion completed")
	}

	return nil
}
