package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

const PresentationMigrationVersion = 47

func init() {
	ledger.Register(ledger.Migration{Version: PresentationMigrationVersion, Name: "conversation-tab-presentation-and-duplicate-provenance", SQL: []string{
		`CREATE TABLE conversation_tab_presentation (
		endpoint_id TEXT NOT NULL REFERENCES surface_endpoints(endpoint_id),
		endpoint_generation INTEGER NOT NULL,
		conversation_id TEXT NOT NULL REFERENCES conversations(conversation_id),
		presentation_revision INTEGER NOT NULL CHECK(presentation_revision>0),
		pinned INTEGER NOT NULL CHECK(pinned IN(0,1)),
		muted INTEGER NOT NULL CHECK(muted IN(0,1)),
		updated_at TEXT NOT NULL,
		PRIMARY KEY(endpoint_id,endpoint_generation,conversation_id))`,
		`CREATE INDEX conversation_tab_presentation_conversation ON conversation_tab_presentation(conversation_id)`,
	}})
}
