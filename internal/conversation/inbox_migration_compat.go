package conversation

// Transitional wave B compatibility. The tables these migrations created are
// gone: inbox, wake, live-control and Discord delivery state is in process or
// a transcript line. Wave C deletes these names with their remaining callers.

const DiscordAdminConfigMigrationVersion = 90
