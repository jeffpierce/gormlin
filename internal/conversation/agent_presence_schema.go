package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// AgentPresenceMigrationVersion is reserved by the standing-agent continuity
// contract. It stores host registrations separately from GUI selections.
const AgentPresenceMigrationVersion = 59

func init() {
	ledger.Register(ledger.Migration{Version: AgentPresenceMigrationVersion, Name: "conversation-agent-presence", SQL: []string{
		`CREATE TABLE agent_presence_registrations (
			registration_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
			standing_agent_id TEXT NOT NULL REFERENCES standing_agents(standing_agent_id),
			route_id TEXT NOT NULL REFERENCES standing_routes(standing_route_id),
			route_revision INTEGER NOT NULL CHECK(route_revision>0),
			conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
			head_id TEXT NOT NULL,
			generation INTEGER NOT NULL CHECK(generation>=0),
			endpoint_id TEXT NOT NULL REFERENCES surface_endpoints(endpoint_id),
			endpoint_generation INTEGER NOT NULL CHECK(endpoint_generation>0),
			host_id TEXT NOT NULL,
			lease_revision INTEGER NOT NULL CHECK(lease_revision>0),
			state TEXT NOT NULL CHECK(state IN ('registered','withdrawn')),
			expires_at TEXT NOT NULL,
			renewed_at TEXT NOT NULL,
			withdrawn_at TEXT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX agent_presence_lookup ON agent_presence_registrations(principal_id,standing_agent_id,state,registration_id)`,
		`CREATE INDEX agent_presence_endpoint ON agent_presence_registrations(endpoint_id,endpoint_generation,state)`,
		`CREATE TABLE agent_presence_actions (
			command_id TEXT PRIMARY KEY,
			principal_id TEXT NOT NULL REFERENCES conversation_principals(principal_id),
			endpoint_id TEXT NOT NULL REFERENCES surface_endpoints(endpoint_id),
			endpoint_generation INTEGER NOT NULL,
			action TEXT NOT NULL,
			request_digest TEXT NOT NULL,
			registration_id TEXT NOT NULL REFERENCES agent_presence_registrations(registration_id),
			result_json TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`,
		`CREATE INDEX agent_presence_actions_registration ON agent_presence_actions(registration_id,created_at)`,
	}})
}
