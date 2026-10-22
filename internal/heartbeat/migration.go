package heartbeat

import "github.com/jeffpierce/gormlin/internal/ledger"

// Migration is returned to the complete composition because migration
// versions are process-global and version 55 is owned by another domain.
const MigrationVersion = 56

func Migration() ledger.Migration {
	return ledger.Migration{Version: MigrationVersion, Name: "heartbeat-schedules-and-occurrences", SQL: []string{
		`CREATE TABLE heartbeat_schedules (
			schedule_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL CHECK(length(principal_id)>0),
			revision INTEGER NOT NULL CHECK(revision>0),
			standing_agent_id TEXT NOT NULL CHECK(length(standing_agent_id)>0),
			destination_json TEXT NOT NULL,
			binding_json TEXT NOT NULL,
			expected_config_revision INTEGER NOT NULL CHECK(expected_config_revision>0),
			interval_seconds INTEGER NOT NULL CHECK(interval_seconds>=30),
			prompt_json TEXT NOT NULL,
			enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
			next_due_at TEXT NOT NULL,
			last_due_sequence INTEGER NOT NULL DEFAULT 0 CHECK(last_due_sequence>=0),
			last_occurrence_id TEXT NULL,
			last_wake_origin_id TEXT NULL,
			last_enrollment_sequence INTEGER NULL CHECK(last_enrollment_sequence IS NULL OR last_enrollment_sequence>0),
			last_hold_reason TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL
		)`,
		`CREATE INDEX heartbeat_schedules_due ON heartbeat_schedules(enabled,next_due_at)`,
		`CREATE TABLE heartbeat_occurrences (
			occurrence_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL CHECK(length(principal_id)>0),
			schedule_id TEXT NOT NULL REFERENCES heartbeat_schedules(schedule_id),
			schedule_revision INTEGER NOT NULL CHECK(schedule_revision>0),
			due_sequence INTEGER NOT NULL CHECK(due_sequence>0),
			due_at TEXT NOT NULL,
			destination_json TEXT NOT NULL,
			binding_json TEXT NOT NULL,
			expected_config_revision INTEGER NOT NULL CHECK(expected_config_revision>0),
			qualified_config_revision INTEGER NOT NULL CHECK(qualified_config_revision>=0),
			prompt_json TEXT NOT NULL,
			state TEXT NOT NULL CHECK(state IN ('pending','enrolled','held')),
			resolution TEXT NOT NULL DEFAULT '',
			resolution_revision INTEGER NOT NULL DEFAULT 0 CHECK(resolution_revision>=0),
			resolution_reference_id TEXT NULL,
			hold_reason TEXT NOT NULL DEFAULT '',
			wake_origin_id TEXT NULL,
			enrollment_sequence INTEGER NULL CHECK(enrollment_sequence IS NULL OR enrollment_sequence>0),
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			UNIQUE(schedule_id,due_sequence)
		)`,
		`CREATE INDEX heartbeat_occurrences_schedule ON heartbeat_occurrences(schedule_id,due_sequence DESC)`,
		`CREATE INDEX heartbeat_occurrences_principal ON heartbeat_occurrences(principal_id,created_at)`,
		`CREATE TABLE heartbeat_occurrence_resolutions (
			resolution_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL CHECK(length(principal_id)>0),
			occurrence_id TEXT NOT NULL REFERENCES heartbeat_occurrences(occurrence_id),
			revision INTEGER NOT NULL CHECK(revision>0),
			command_id TEXT NOT NULL CHECK(length(command_id)>0),
			resolution TEXT NOT NULL,
			reference_id TEXT NOT NULL CHECK(length(reference_id)>0),
			hold_reason TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			UNIQUE(occurrence_id,revision),
			UNIQUE(principal_id,command_id)
		)`,
		`CREATE INDEX heartbeat_occurrence_resolutions_occurrence ON heartbeat_occurrence_resolutions(occurrence_id,revision)`,
		`CREATE TABLE heartbeat_commands (
			principal_id TEXT NOT NULL CHECK(length(principal_id)>0),
			scope TEXT NOT NULL CHECK(length(scope)>0),
			command_id TEXT NOT NULL CHECK(length(command_id)>0),
			request_digest TEXT NOT NULL CHECK(length(request_digest)=64),
			result_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			PRIMARY KEY(principal_id,scope,command_id)
		)`,
	}}
}

// RouteModelMigration adds explicit, binding-free provider choices to new
// heartbeat schedules and frozen occurrences. Existing binding_json values
// remain readable as historical schedules.
const RouteModelMigrationVersion = 65

func RouteModelMigration() ledger.Migration {
	return ledger.Migration{Version: RouteModelMigrationVersion, Name: "heartbeat-route-model-choice", SQL: []string{
		`ALTER TABLE heartbeat_schedules ADD COLUMN route_model_json TEXT NULL`,
		`ALTER TABLE heartbeat_occurrences ADD COLUMN route_model_json TEXT NULL`,
	}}
}
