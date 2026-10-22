package dag_test

import (
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/runartifacts"
	"github.com/jeffpierce/gormlin/internal/teams"
)

// The event reader now consumes the host's post-99 schema. Register the actual
// host values outside package dag: runartifacts itself depends on dag.
func init() {
	for _, migration := range []ledger.Migration{
		runartifacts.Migration(), review.RunSetMigration(), teams.ChannelsMigration(),
		dag.LogOutcomeMigration(),
	} {
		ledger.Register(migration)
	}
}
