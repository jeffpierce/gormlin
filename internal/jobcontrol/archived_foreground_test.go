package jobcontrol

import (
	"context"
	"encoding/json"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/joboutput"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestResumedWaitReturnsArchivedInlineResult(t *testing.T) {
	h, err := homes.Open(t.TempDir(), slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	target := seam.JobTarget{JobID: "foreground", JobAttemptID: "attempt"}
	record := seam.JobRecord{JobTarget: target, ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobFailed, ReasonCode: "launch_failed"}
	waiter := seam.JobWaiter{JobWaiterTarget: seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: target, WaiterID: "waiter"}}, State: seam.JobWaiterAttached}
	raw, err := json.Marshal(map[string]any{"record": record, "waiter": waiter})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "foreground", Kind: jobs.Kind, State: jobfiles.StateFailed, Body: raw}); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive("foreground"); err != nil {
		t.Fatal(err)
	}
	store := jobs.NewStore(h, slog.Default())
	a := Authority{Options: Options{Store: store, OutputStore: joboutput.NewStore(h, objects.Store{Root: t.TempDir()}, store, slog.Default()), Logger: slog.Default()}}
	result, err := a.WaitForeground(context.Background(), seam.JobControlActor{}, waiter.JobWaiterIdentity)
	if err != nil || result.Status.Job.ReasonCode != "launch_failed" || result.Waiter.WaiterID != "waiter" {
		t.Fatalf("reason=%q waiter=%q err=%v", result.Status.Job.ReasonCode, result.Waiter.WaiterID, err)
	}
}
