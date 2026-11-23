package storagesweep

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestManualRearchiveStartsANewRetentionPeriod(t *testing.T) {
	e := newEnv(t)
	const id = "rearchived"
	if err := e.life.RegisterDeleteGuard(seam.StorageKindCommand, func(ctx context.Context, job jobfiles.Job) error {
		return goals.VerifyCommandJobDisposition(ctx, e.jobs, job)
	}); err != nil {
		t.Fatal(err)
	}
	if err := e.life.SetDeleteFence(seam.StorageKindCommand, func(ctx context.Context, job jobfiles.Job) (func(), error) {
		return nil, jobs.VerifyDeleteResult(ctx, job, nil)
	}); err != nil {
		t.Fatal(err)
	}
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
