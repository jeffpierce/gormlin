package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

func init() {
	ledger.Register(ledger.Migration{Version: 69, Name: "conversation-model-choice-command-acks", SQL: []string{
		`CREATE TABLE conversation_model_choice_commands (
			command_id TEXT PRIMARY KEY,
			action TEXT NOT NULL CHECK(action IN ('conversation-model-choice-set','principal-model-choice-default-set')),
			request_digest TEXT NOT NULL,
			principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
			endpoint_id TEXT NOT NULL REFERENCES surface_endpoints(endpoint_id),
			endpoint_generation INTEGER NOT NULL CHECK(endpoint_generation>0),
			conversation_id TEXT NULL REFERENCES conversations(conversation_id),
			attachment_id TEXT NULL,
			attachment_revision INTEGER NULL,
			result_json TEXT NOT NULL,
			created_at TEXT NOT NULL,
			CHECK((action='conversation-model-choice-set' AND conversation_id IS NOT NULL
				AND attachment_id IS NOT NULL AND attachment_revision>0) OR
				(action='principal-model-choice-default-set' AND conversation_id IS NULL
				AND attachment_id IS NULL AND attachment_revision IS NULL))
		)`}})
}
