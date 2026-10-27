package teams

// Retired ledger migrations. Teams messages are transcript lines and channels
// are the settings.json "teams" section; these carry no SQL and stay only so
// the composition root and old tests compile until wave C deletes them.
const (
	MigrationVersion         = 41
	DeliveryMigrationVersion = 58
	ActivityMigrationVersion = 60
)
