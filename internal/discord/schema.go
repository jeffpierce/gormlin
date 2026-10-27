package discord

// Retired ledger migrations. Discord settings are the settings.json "discord"
// section and delivery positions are rebuilt in memory; these carry no SQL and
// stay only so the composition root compiles until wave C deletes them.
const MigrationVersion = 90
