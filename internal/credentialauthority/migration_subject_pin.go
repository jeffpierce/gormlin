package credentialauthority

import "github.com/jeffpierce/gormlin/internal/ledger"

const SubjectPinMigrationVersion = 19

func init() {
	ledger.Register(ledger.Migration{Version: SubjectPinMigrationVersion, Name: "credential-subject-pins", SQL: []string{
		"CREATE TABLE credential_subject_pins (pin_id TEXT PRIMARY KEY, account_id TEXT NOT NULL, namespace TEXT NOT NULL, subject_value TEXT NOT NULL, revision INTEGER NOT NULL CHECK(revision > 0), config_revision TEXT NOT NULL, command_id TEXT NOT NULL, created_at TEXT NOT NULL, UNIQUE(account_id,namespace))",
		"CREATE TABLE credential_subject_pin_observations (observation_id TEXT PRIMARY KEY, pin_id TEXT NOT NULL REFERENCES credential_subject_pins(pin_id), account_id TEXT NOT NULL, namespace TEXT NOT NULL, reference_id TEXT NOT NULL, source_id TEXT NOT NULL, source_revision INTEGER NOT NULL CHECK(source_revision > 0), config_revision TEXT NOT NULL, command_id TEXT NOT NULL)",
		"ALTER TABLE credential_generations ADD COLUMN pin_id TEXT",
		"ALTER TABLE credential_generations ADD COLUMN pin_revision INTEGER",
		"CREATE INDEX credential_subject_pins_account ON credential_subject_pins(account_id,namespace)",
	}})
}
