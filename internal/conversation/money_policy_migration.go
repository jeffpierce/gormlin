package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// The ledger applies each migration in one writer transaction. Rebuilding this
// leaf table extends its kind constraint while copying every existing consent
// row unchanged. No table references this table; its parent foreign keys stay.
func MoneyPolicyMigration() ledger.Migration {
	return ledger.Migration{Version: 106, Name: "money-policy-overrides", SQL: []string{
		`CREATE TABLE conversation_policy_overrides_v106 (
		 operation_id TEXT NOT NULL REFERENCES dispatch_intents(operation_id),
		 kind TEXT NOT NULL CHECK(kind IN ('count','time','money')), policy_id TEXT NOT NULL,
		 ruling_command_id TEXT NOT NULL REFERENCES conversation_policy_rulings(command_id),
		 config_command_id TEXT NOT NULL, config_revision TEXT NOT NULL, rule_json TEXT NOT NULL,
		 PRIMARY KEY(operation_id,kind,policy_id)
		)`,
		`INSERT INTO conversation_policy_overrides_v106
		 (operation_id,kind,policy_id,ruling_command_id,config_command_id,config_revision,rule_json)
		 SELECT operation_id,kind,policy_id,ruling_command_id,config_command_id,config_revision,rule_json
		 FROM conversation_policy_overrides`,
		`DROP TABLE conversation_policy_overrides`,
		`ALTER TABLE conversation_policy_overrides_v106 RENAME TO conversation_policy_overrides`,
	}}
}
