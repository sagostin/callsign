package backup

import (
	"strings"

	"gorm.io/gorm"
)

// The columns that hold another row's id, so import can renumber them.
// Foreign keys the database declares are read from it as well; this list
// adds the ones it doesn't declare. tenant_id always points at tenants.
// A UUID reference (dialplan_uuid) needs no entry: import renews every
// UUID wherever it appears. Destinations (a type and a target) are in
// destinations.go.
var refColumns = map[string]map[string]string{
	"account_code_checks":      {"connector_id": "connectors"},
	"api_keys":                 {"created_by": "users"},
	"audit_logs":               {"user_id": "users"},
	"broadcast_campaigns":      {"recording_id": "recordings"},
	"call_handling_rules":      {"extension_id": "extensions", "profile_id": "extension_profiles"},
	"call_recordings":          {"call_record_id": "call_records", "conference_id": "conferences", "extension_id": "extensions"},
	"broadcast_opt_outs":       {"campaign_id": "broadcast_campaigns"},
	"broadcast_recipients":     {"campaign_id": "broadcast_campaigns"},
	"call_records":             {"extension_id": "extensions", "user_id": "users"},
	"chat_attachments":         {"message_id": "chat_messages"},
	"chat_messages":            {"thread_id": "chat_threads", "reply_to_id": "chat_messages"},
	"chat_queue_agents":        {"queue_id": "chat_queues", "extension_id": "extensions"},
	"chat_queues":              {"business_hours_id": "time_conditions"},
	"chat_read_receipts":       {"message_id": "chat_messages", "extension_id": "extensions"},
	"chat_room_members":        {"room_id": "chat_rooms", "extension_id": "extensions"},
	"chat_rooms":               {"created_by_id": "extensions"},
	"chat_thread_reads":        {"thread_id": "chat_threads", "last_read_id": "chat_messages"},
	"chat_threads":             {"contact_id": "contacts", "queue_id": "chat_queues", "room_id": "chat_rooms"},
	"conferences":              {"owner_extension_id": "extensions"},
	"conference_members":       {"conference_id": "conferences", "extension_id": "extensions"},
	"conversations":            {"extension_id": "extensions"},
	"default_outbound_routes":  {"gateway_id": "gateways", "gateway2_id": "gateways", "global_route_id": "default_outbound_routes", "time_condition_id": "time_conditions", "number_list_id": "number_lists"},
	"destinations":             {"fax_detect_box_id": "fax_boxes", "sms_provider_id": "messaging_providers", "own_trunk_id": "gateways", "return_time_condition_id": "time_conditions", "missed_text_hours_id": "time_conditions", "missed_text_from_id": "destinations", "queue_skill_id": "queue_skills"},
	"device_lines":             {"device_id": "devices", "extension_id": "extensions"},
	"device_profiles":          {"firmware_id": "firmwares", "template_id": "device_templates"},
	"device_templates":         {"firmware_id": "firmwares", "parent_id": "device_templates"},
	"devices":                  {"firmware_id": "firmwares", "profile_id": "device_profiles", "template_id": "device_templates", "user_id": "users", "location_id": "locations"},
	"event_subscriptions":      {"connector_id": "connectors"},
	"extension_profiles":       {"class_of_service_id": "classes_of_service", "location_id": "locations"},
	"extensions":               {"location_id": "locations", "site_id": "sites", "user_id": "users", "class_of_service_id": "classes_of_service", "profile_id": "extension_profiles"},
	"fax_attempts":             {"fax_job_id": "fax_jobs"},
	"fax_deliveries":           {"endpoint_id": "fax_endpoints", "fax_job_id": "fax_jobs"},
	"fax_endpoints":            {"fax_box_id": "fax_boxes"},
	"fax_jobs":                 {"fax_box_id": "fax_boxes"},
	"fax_mailboxes":            {"fax_box_id": "fax_boxes"},
	"fax_notification_logs":    {"fax_job_id": "fax_jobs"},
	"fax_page_results":         {"fax_job_id": "fax_jobs"},
	"feature_codes":            {"group_id": "page_groups"},
	"greeting_scripts":         {"user_id": "users", "extension_id": "extensions", "profile_id": "speech_profiles"},
	"identity_providers":       {"permission_group_id": "permission_groups"},
	"ivr_menu_options":         {"ivr_menu_id": "ivr_menus"},
	"locations":                {"system_number_id": "system_numbers"},
	"media_files":              {"profile_id": "speech_profiles"},
	"message_events":           {"chat_message_id": "chat_messages", "connector_id": "connectors", "message_id": "messages"},
	"message_media":            {"message_id": "messages"},
	"messages":                 {"conversation_id": "conversations", "extension_id": "extensions", "provider_id": "messaging_providers"},
	"messaging_connector_logs": {"connector_id": "connectors"},
	"messaging_numbers":        {"provider_id": "messaging_providers", "extension_id": "extensions"},
	"missed_call_records":      {"ring_group_id": "ring_groups"},
	"page_group_destinations":  {"page_group_id": "page_groups", "extension_id": "extensions"},
	"provisioning_variables":   {"device_id": "devices"},
	"queue_agents":             {"queue_id": "queues", "extension_id": "extensions"},
	"queue_callbacks":          {"queue_id": "queues", "skill_id": "queue_skills"},
	"queue_skill_agents":       {"skill_id": "queue_skills", "extension_id": "extensions"},
	"call_surveys":             {"queue_id": "queues"},
	"queue_visits":             {"queue_id": "queues"},
	"ring_group_destinations":  {"ring_group_id": "ring_groups", "extension_id": "extensions"},
	"sites":                    {"location_id": "locations"},
	"sms_number_assignments":   {"destination_id": "destinations", "extension_id": "extensions"},
	"system_numbers":           {"destination_id": "destinations", "messaging_number_id": "messaging_numbers", "number_group_id": "number_groups", "gateway_id": "gateways"},
	"tenants":                  {"profile_id": "tenant_profiles"},
	"time_conditions":          {"holiday_list_id": "holiday_lists"},
	"transcript_summaries":     {"custom_template_id": "summary_templates", "profile_id": "llm_profiles", "transcription_id": "transcriptions"},
	"transcription_segments":   {"transcription_id": "transcriptions"},
	"transcriptions":           {"call_recording_id": "call_recordings"},
	"users":                    {"extension_id": "extensions", "permission_group_id": "permission_groups"},
	"voicemail_boxes":          {"extension_id": "extensions"},
	"number_list_entries":      {"list_id": "number_lists"},
	"on_call_lists":            {"box_id": "voicemail_boxes"},
	"voicemail_messages":       {"box_id": "voicemail_boxes"},
}

// Columns whose table depends on a type column in the same row: the
// type column, then the table for each of its values. Other values are
// left as they are.
var polyColumns = map[string]map[string]struct {
	by     string
	tables map[string]string
}{
	"setting_values":       {"scope_id": {"scope", map[string]string{"tenant": "tenants", "extension": "extensions"}}},
	"module_states":        {"scope_id": {"scope", map[string]string{"tenant": "tenants", "extension": "extensions"}}},
	"chat_messages":        {"sender_id": {"sender_type", map[string]string{"extension": "extensions", "user": "users", "contact": "contacts"}}},
	"chat_thread_reads":    {"reader_id": {"reader_type", map[string]string{"extension": "extensions", "user": "users"}}},
	"fax_endpoints":        {"type_id": {"type", map[string]string{"box": "fax_boxes", "tenant": "tenants"}}},
	"transcript_summaries": {"source_id": {"source_type", map[string]string{"recording": "call_recordings", "voicemail": "voicemail_messages"}}},
}

// systemKeyColumns name a system-wide row, so a reference
// to it can be matched on another server: the first of these the table
// has.
var systemKeyColumns = []string{"name", "username", "profile_name", "domain", "phone_number", "code", "version"}

// systemKey is the column to match a table's system-wide rows by, "" when
// it has none.
func systemKey(db *gorm.DB, table string) string {
	if table == "gateways" { // its username is the carrier's, not a name
		return "gateway_name"
	}
	for _, c := range systemKeyColumns {
		if db.Migrator().HasColumn(table, c) {
			return c
		}
	}
	return ""
}

// declaredFKs reads the database's foreign keys: table → column → the
// table it points at (id columns only; UUID ones are renewed instead).
func declaredFKs(db *gorm.DB) map[string]map[string]string {
	out := map[string]map[string]string{}
	add := func(t, c, target, targetCol string) {
		if targetCol != "id" {
			return
		}
		if out[t] == nil {
			out[t] = map[string]string{}
		}
		out[t][c] = target
	}
	switch db.Dialector.Name() {
	case "postgres":
		var rows []struct{ T, C, Target, TargetCol string }
		db.Raw(`SELECT tc.table_name AS t, kcu.column_name AS c, ccu.table_name AS target, ccu.column_name AS target_col
			FROM information_schema.table_constraints tc
			JOIN information_schema.key_column_usage kcu ON tc.constraint_name = kcu.constraint_name AND tc.table_schema = kcu.table_schema
			JOIN information_schema.constraint_column_usage ccu ON ccu.constraint_name = tc.constraint_name AND ccu.table_schema = tc.table_schema
			WHERE tc.constraint_type = 'FOREIGN KEY' AND tc.table_schema = current_schema()`).Scan(&rows)
		for _, r := range rows {
			add(r.T, r.C, r.Target, r.TargetCol)
		}
	case "sqlite":
		tables, _ := db.Migrator().GetTables()
		for _, t := range tables {
			var rows []struct {
				Table string
				From  string
				To    string
			}
			db.Raw(`SELECT "table", "from", "to" FROM pragma_foreign_key_list(?)`, t).Scan(&rows)
			for _, r := range rows {
				add(t, r.From, r.Table, r.To)
			}
		}
	}
	return out
}

// refsFor is every reference column of a table: declared, listed, and
// tenant_id.
func refsFor(table string, declared map[string]map[string]string) map[string]string {
	out := map[string]string{"tenant_id": "tenants"}
	for c, t := range refColumns[table] {
		out[c] = t
	}
	for c, t := range declared[table] {
		out[c] = t
	}
	return out
}

// isUUIDColumn: a column that holds a UUID, renewed on import.
func isUUIDColumn(c string) bool { return c == "uuid" || strings.HasSuffix(c, "_uuid") }
