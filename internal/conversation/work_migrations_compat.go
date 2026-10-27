package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// Wave B conv-work: the work-item tables are gone (work items are in-process
// state). These names remain only so host composition still compiles; each is
// an empty migration. Wave C deletes them with the ledger.

// Version numbers the retired migrations held; kept for host composition.
const (
	WorkDispatchMigrationVersion          = 23
	WorkAdmissionDecisionMigrationVersion = 24
	WorkExecutionMigrationVersion         = 26
	WorkFrameMigrationVersion             = 22
	WorkContinuationMigrationVersion      = 77
	WorkOperatorStopMigrationVersion      = 78
	JobResultPublicationMigrationVersion  = 35
)

func retiredWorkMigration(version int, name string) ledger.Migration {
	return ledger.Migration{Version: version, Name: name}
}

// WorkDispatchMigration is retired.
func WorkDispatchMigration() ledger.Migration {
	return retiredWorkMigration(23, "conversation-work-dispatch")
}

// WorkAdmissionDecisionMigration is retired.
func WorkAdmissionDecisionMigration() ledger.Migration {
	return retiredWorkMigration(24, "conversation-work-admission-decisions")
}

// WorkExecutionMigration is retired.
func WorkExecutionMigration() ledger.Migration {
	return retiredWorkMigration(26, "conversation-work-execution")
}

// WorkFrameMigration is retired.
func WorkFrameMigration() ledger.Migration {
	return retiredWorkMigration(22, "conversation-common-frame-ownership")
}

// WakeAdmissionMigration is retired.
func WakeAdmissionMigration() ledger.Migration {
	return retiredWorkMigration(21, "conversation-wake-admission")
}

// WorkContinuationMigration is retired.
func WorkContinuationMigration() ledger.Migration {
	return retiredWorkMigration(77, "conversation-work-continuations")
}

// WorkOperatorStopMigration is retired.
func WorkOperatorStopMigration() ledger.Migration {
	return retiredWorkMigration(78, "conversation-work-operator-stop")
}

// WorkingTurnSourceFrameMigration is retired.
func WorkingTurnSourceFrameMigration() ledger.Migration {
	return retiredWorkMigration(80, "working-turn-source-frame-checkpoint")
}

// JobResultPublicationMigration is retired.
func JobResultPublicationMigration() ledger.Migration {
	return retiredWorkMigration(35, "conversation-job-result-publications")
}
