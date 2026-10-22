package dag

import (
	dagschema "github.com/jeffpierce/gormlin/internal/dag/schema"
	"github.com/jeffpierce/gormlin/internal/ledger"
)

func agentSubmissionMigration() ledger.Migration {
	return dagschema.AgentSubmissionMigration()
}
