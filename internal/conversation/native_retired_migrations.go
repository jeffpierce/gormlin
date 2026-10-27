package conversation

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
