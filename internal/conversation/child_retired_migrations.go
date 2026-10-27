package conversation

import "github.com/jeffpierce/gormlin/internal/ledger"

// The child, child-result, capture-refusal and child-stop tables are gone
// (wave B conv-child): a child's assignment is a jobs/<id>.json file of kind
// "child" and everything else about a child lives in the process. These
// empty shims keep cmd/gormlin and the old dependency tests compiling until
// wave C deletes them together with the ledger.
const (
	ChildAdmissionMigrationVersion            = 20
	ChildResultMigrationVersion               = 25
	ChildStopMigrationVersion                 = 27
	ChildResultCaptureRefusalMigrationVersion = 110
)

func ChildAdmissionMigration() ledger.Migration {
	return ledger.Migration{Version: ChildAdmissionMigrationVersion, Name: "conversation-child-admission"}
}

func ChildResultMigration() ledger.Migration {
	return ledger.Migration{Version: ChildResultMigrationVersion, Name: "conversation-child-result-capture"}
}

func ChildStopMigration() ledger.Migration {
	return ledger.Migration{Version: ChildStopMigrationVersion, Name: "conversation-child-stop"}
}

func ChildResultCaptureRefusalMigration() ledger.Migration {
	return ledger.Migration{Version: ChildResultCaptureRefusalMigrationVersion, Name: "conversation-child-result-capture-refusal"}
}
