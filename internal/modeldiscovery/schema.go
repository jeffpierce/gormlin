package modeldiscovery

import "github.com/jeffpierce/gormlin/internal/ledger"

// The ledger is deleted and the inventory is in process only. Migration and
// RouteMigration keep their names so callers compile until wave C removes
// them; they carry no SQL.
func Migration() ledger.Migration {
	return ledger.Migration{Version: 38, Name: "provider-model-discovery"}
}

func RouteMigration() ledger.Migration {
	return ledger.Migration{Version: 64, Name: "provider-route-model-discovery"}
}
