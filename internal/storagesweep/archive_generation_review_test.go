package storagesweep

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reviewer's reproduction (R4): a command job archived, restored and archived again by a person gets a new retention
// period. The archive time is written by the lifecycle's own move, so the second archive replaces the first one.
func TestManualRearchiveStartsANewRetentionPeriod(t *testing.T) {
	e := newEnv(t)
	const id = "rearchived"
	record := seam.JobRecord{JobTarget: seam.JobTarget{JobID: id, JobAttemptID: "attempt"}, ReceiptID: "receipt", State: seam.JobTerminal}
	e.write(id, seam.StorageKindCommand, jobfiles.StateDone, map[string]any{"record": record})
	e.advance(25 * time.Hour)
	e.sweep()
	if !e.archived(id) {
		t.Fatal("initial sweep did not archive the command job")
	}

	e.advance(31 * day)
	e.settings.set(seam.StorageSettings{DeleteArchivedCommandJobsAfterDays: 30})
	if err := e.life.Service.Unarchive(id, "operator"); err != nil {
		t.Fatal(err)
	}
	if err := e.life.Service.Archive(id, "operator"); err != nil {
		t.Fatal(err)
	}
	if !e.archived(id) {
		t.Fatal("operator did not rearchive the command job")
	}

	reply := e.sweep()
	if !e.archived(id) || reply.Deleted != 0 {
		t.Fatalf("sweep deleted a newly rearchived command using the previous archive's age: deleted=%d", reply.Deleted)
	}
}
