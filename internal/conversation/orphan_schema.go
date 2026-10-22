package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() {
	ledger.Register(ledger.Migration{Version: 12, Name: "ordinary-orphan-owner-recovery", SQL: []string{
		`CREATE TABLE endpoint_processes (
		 endpoint_id TEXT PRIMARY KEY REFERENCES surface_endpoints(endpoint_id), endpoint_generation INTEGER NOT NULL,
		 machine_id TEXT NOT NULL, process_id INTEGER NOT NULL CHECK(process_id>0), creation_token TEXT NOT NULL,
		 created_at TEXT NOT NULL)`,
		`CREATE TABLE orphan_observations (
		 observation_id TEXT PRIMARY KEY, operation_id TEXT NOT NULL REFERENCES dispatch_intents(operation_id),
		 conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id), head_id TEXT NOT NULL, generation INTEGER NOT NULL,
		 invoking_attachment_id TEXT NOT NULL REFERENCES conversation_attachments(attachment_id),
		 request_json TEXT NOT NULL, owner_json TEXT NOT NULL, identity_json TEXT NOT NULL,
		 observation_json TEXT NOT NULL, result_json TEXT NOT NULL, purpose TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX orphan_observations_operation ON orphan_observations(operation_id,created_at)`,
		`CREATE TABLE orphan_releases (
		 command_id TEXT PRIMARY KEY REFERENCES conversation_actions(command_id), source_operation_id TEXT NOT NULL UNIQUE REFERENCES dispatch_intents(operation_id),
		 prior_observation_id TEXT NOT NULL REFERENCES orphan_observations(observation_id),
		 fresh_observation_id TEXT NOT NULL REFERENCES orphan_observations(observation_id))`,
	}})
}
