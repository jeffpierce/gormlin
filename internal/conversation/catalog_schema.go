package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// Migration8 expands the directory without changing existing identities.
func init() {
	ledger.Register(ledger.Migration{Version: 8, Name: "conversation-routes-and-attachments", SQL: catalogMigrationSQL})
}

var catalogMigrationSQL = []string{
	`CREATE TABLE conversation_principals (
			singleton INTEGER PRIMARY KEY CHECK(singleton=1), principal_id TEXT NOT NULL UNIQUE,
			created_at TEXT NOT NULL)`,
	`CREATE TABLE standing_agents (standing_agent_id TEXT PRIMARY KEY, created_at TEXT NOT NULL)`,
	`INSERT INTO standing_agents SELECT standing_agent_id, min(created_at) FROM conversations GROUP BY standing_agent_id`,
	`CREATE TABLE conversation_metadata (
			conversation_id TEXT PRIMARY KEY REFERENCES conversations(conversation_id),
			title TEXT NOT NULL, metadata_revision INTEGER NOT NULL CHECK(metadata_revision>0),
			root_conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			parent_conversation_id TEXT NULL REFERENCES conversations(conversation_id), branch_head_id TEXT NULL,
			CHECK((parent_conversation_id IS NULL AND branch_head_id IS NULL AND root_conversation_id=conversation_id)
			 OR (parent_conversation_id IS NOT NULL AND branch_head_id IS NOT NULL)))`,
	`INSERT INTO conversation_metadata SELECT conversation_id,
			CASE WHEN standing_agent_id='agent:prime:main' THEN 'Main' ELSE 'Conversation' END,
			1, conversation_id, NULL, NULL FROM conversations`,
	`CREATE TABLE standing_routes (
			standing_route_id TEXT PRIMARY KEY, route_key TEXT NOT NULL UNIQUE,
			standing_agent_id TEXT NOT NULL REFERENCES standing_agents(standing_agent_id),
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			route_revision INTEGER NOT NULL CHECK(route_revision>0), created_at TEXT NOT NULL)`,
	`CREATE TABLE conversation_catalog_revision (singleton INTEGER PRIMARY KEY CHECK(singleton=1), revision INTEGER NOT NULL)`,
	`INSERT INTO conversation_catalog_revision VALUES(1,0)`,
	`CREATE INDEX conversations_catalog_order ON conversations(created_at, conversation_id)`,
	`CREATE TABLE surface_endpoints (
			endpoint_id TEXT PRIMARY KEY, endpoint_generation INTEGER NOT NULL CHECK(endpoint_generation>0),
			principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
			host_id TEXT NOT NULL, closed INTEGER NOT NULL DEFAULT 0 CHECK(closed IN(0,1)),
			created_at TEXT NOT NULL, closed_at TEXT NULL)`,
	`CREATE TABLE conversation_attachments (
			attachment_id TEXT PRIMARY KEY, attachment_revision INTEGER NOT NULL CHECK(attachment_revision>0),
			endpoint_id TEXT NOT NULL REFERENCES surface_endpoints(endpoint_id), endpoint_generation INTEGER NOT NULL,
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			acknowledged_sequence INTEGER NOT NULL DEFAULT 0 CHECK(acknowledged_sequence>=0),
			closed INTEGER NOT NULL DEFAULT 0 CHECK(closed IN(0,1)), created_at TEXT NOT NULL, closed_at TEXT NULL)`,
	`CREATE UNIQUE INDEX conversation_attachments_open ON conversation_attachments(endpoint_id,endpoint_generation,conversation_id) WHERE closed=0`,
	`CREATE TABLE conversation_actions (
			command_id TEXT PRIMARY KEY, request_digest TEXT NOT NULL, action TEXT NOT NULL,
			operation_id TEXT NOT NULL UNIQUE, trace_id TEXT NOT NULL, receipt_id TEXT NOT NULL UNIQUE,
			endpoint_id TEXT NOT NULL REFERENCES surface_endpoints(endpoint_id),
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			result_json TEXT NOT NULL, created_at TEXT NOT NULL)`,
}
