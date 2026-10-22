package standingagent

import "github.com/jeffpierce/gormlin/internal/ledger"

// SourceMigrationVersion follows the current registry maximum (65). It adds
// only opaque election references; historical definition rows are untouched.
const SourceMigrationVersion = 66

func SourceMigration() ledger.Migration {
	return ledger.Migration{Version: SourceMigrationVersion, Name: "standing-agent-palace-sources", SQL: []string{
		`CREATE TABLE standing_agent_definition_sources (
    standing_agent_id TEXT NOT NULL REFERENCES standing_agents(standing_agent_id),
    definition_revision INTEGER NOT NULL CHECK(definition_revision>0),
    database TEXT NOT NULL CHECK(length(database)>0),
    memory_id INTEGER NOT NULL CHECK(memory_id>0),
    snapshot_digest TEXT NOT NULL CHECK(length(snapshot_digest)=64),
    body_digest TEXT NOT NULL CHECK(length(body_digest)=64),
    definition_digest TEXT NOT NULL CHECK(length(definition_digest)=64),
    config_revision INTEGER NOT NULL REFERENCES configuration_revisions(revision) DEFERRABLE INITIALLY DEFERRED CHECK(config_revision>0),
    captured_at TEXT NOT NULL,
    PRIMARY KEY (standing_agent_id,definition_revision)
   )`,
		`CREATE INDEX standing_agent_sources_config_idx ON standing_agent_definition_sources(config_revision,standing_agent_id)`,
	}}
}
