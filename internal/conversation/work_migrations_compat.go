package conversation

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
