package jobs

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The storage sweep's delete keeps a command whose result is owed or whose processes may still exist; a person's
// own delete is not asked (gormlin:189).
func TestUnattendedDeleteKeepsOwedResultsAndRetainedResources(t *testing.T) {
	r := newArchiveRig(t)
	r.command("plain", "", 0)
	target := func(id string) seam.JobTarget {
		return seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}
	}
	owed := seam.JobRecord{JobTarget: target("owed"), ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobSucceeded}
	waiter := &seam.JobWaiter{State: seam.JobWaiterTerminal, TransferCommandID: "transfer"}
	waiter.JobTarget, waiter.WaiterID = target("owed"), "waiter"
	if err := r.s.save(body{Record: owed, Waiter: waiter}); err != nil {
		t.Fatal(err)
	}
	kept := seam.JobRecord{JobTarget: target("kept"), ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobInterrupted,
		ResourceResolution: &seam.JobResourceResolution{Disposition: seam.JobResolutionKeepResources}}
	if err := r.s.save(body{Record: kept}); err != nil {
		t.Fatal(err)
	}
	read := func(id string) jobfiles.Job {
		job, err := r.h.Jobs.Read(id)
		if err != nil {
			t.Fatal(err)
		}
		return job
	}
	person, sweep := context.Background(), jobfiles.WithUnattendedDelete(context.Background())
	for _, id := range []string{"plain", "owed", "kept"} {
		if err := r.s.VerifyUnattendedDelete(person, read(id)); err != nil {
			t.Errorf("a person's delete of %s was refused: %v", id, err)
		}
	}
	if err := r.s.VerifyUnattendedDelete(sweep, read("plain")); err != nil {
		t.Errorf("a finished command that owes nothing was kept: %v", err)
	}
	if err := r.s.VerifyUnattendedDelete(sweep, read("owed")); !errors.Is(err, ErrResultOwed) || !strings.Contains(err.Error(), "no delivery is recorded yet") {
		t.Errorf("an owed result was not kept with its reason: %v", err)
	}
	if err := r.s.VerifyUnattendedDelete(sweep, read("kept")); !errors.Is(err, ErrResourcesRetained) {
		t.Errorf("a command that may still hold processes was not kept: %v", err)
	}
}

// With no archived command jobs on disk (the usual case once the sweep deletes them), the warm-up is one directory
// listing: nothing is read, nothing is logged at INFO, and nothing is remembered of jobs that are gone.
func TestWarmUpWithAnEmptyArchiveReadsNothing(t *testing.T) {
	r := newArchiveRig(t)
	r.command("old", "", 0)
	if err := r.h.Jobs.Archive("old"); err != nil {
		t.Fatal(err)
	}
	r.s.WarmArchived(context.Background())
	if _, known, _ := r.s.archivedKnown("old"); !known {
		t.Fatal("setup: the archived job was not read")
	}
	if err := r.h.Jobs.Delete("old", "test"); err != nil {
		t.Fatal(err)
	}
	r.logs.Reset()
	r.s.WarmArchived(context.Background())
	if _, known, _ := r.s.archivedKnown("old"); known {
		t.Fatal("a deleted archived job is still remembered")
	}
	if strings.Contains(r.logs.String(), "archived command jobs indexed") || strings.Contains(r.logs.String(), "level=WARN") {
		t.Fatalf("an empty archive was read or warned about:\n%s", r.logs.String())
	}
}
