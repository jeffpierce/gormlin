package standingagent

import "github.com/jeffpierce/gormlin/internal/ledger"

const MigrationVersion = 28

// Migration is returned to trusted root composition, which registers the
// reserved version after the conversation child-stop migration.
func Migration() ledger.Migration {
	return ledger.Migration{
		Version: MigrationVersion,
		Name:    "standing-agent-definitions",
		SQL: []string{
			`CREATE TABLE standing_agent_definitions (
    standing_agent_id TEXT NOT NULL REFERENCES standing_agents(standing_agent_id),
    definition_revision INTEGER NOT NULL CHECK(definition_revision>0),
    display_name TEXT NOT NULL,
    enabled INTEGER NOT NULL CHECK(enabled IN (0,1)),
    instructions TEXT NOT NULL,
    default_model_binding_id TEXT NOT NULL,
    digest TEXT NOT NULL,
    config_revision INTEGER NOT NULL REFERENCES configuration_revisions(revision) DEFERRABLE INITIALLY DEFERRED CHECK(config_revision>0),
    created_at TEXT NOT NULL,
    PRIMARY KEY (standing_agent_id, definition_revision)
   )`,
			`CREATE INDEX standing_agent_definitions_digest_idx ON standing_agent_definitions (digest)`,
		},
	}
}
