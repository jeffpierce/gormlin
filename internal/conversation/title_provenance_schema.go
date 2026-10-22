package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

func TitleProvenanceMigration() ledger.Migration {
	return ledger.Migration{Version: 82, Name: "conversation-title-provenance", SQL: []string{
		`ALTER TABLE conversation_metadata ADD COLUMN title_source TEXT NOT NULL DEFAULT 'preserved'
		 CHECK(title_source IN ('preserved','explicit','pending','derived','manual'))`,
	}}
}
