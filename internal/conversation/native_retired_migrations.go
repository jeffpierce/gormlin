package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// The SQL these migrations carried is retired: native checkpoints, compaction
// intents, catalog refreshes and accepted-at repair are in-process or derived.
// The exported constructors remain, empty, only because internal/hostmigrations
// still lists them; wave C deletes both together.
const (
	NativeCatalogRefreshMigrationVersion          = 29
	NativeContextCheckpointMigrationVersion       = 76
	NativeContextCompactionIntentMigrationVersion = 79
	OperationTimestampMigrationVersion            = 81
)

func NativeContextCheckpointMigration() ledger.Migration {
	return ledger.Migration{Version: NativeContextCheckpointMigrationVersion, Name: "retired-native-context-checkpoints"}
}

func NativeContextCompactionIntentMigration() ledger.Migration {
	return ledger.Migration{Version: NativeContextCompactionIntentMigrationVersion, Name: "retired-native-context-compaction-intents"}
}

func OperationTimestampMigration() ledger.Migration {
	return ledger.Migration{Version: OperationTimestampMigrationVersion, Name: "retired-operation-accepted-at-reconciliation"}
}
