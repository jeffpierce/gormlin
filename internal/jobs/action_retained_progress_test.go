package jobs

import (
	"context"
	"fmt"
	"os"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRetainedActionProgressRecoversMissingIndex(t *testing.T) {
	ctx := context.Background()
	h, store, job := actionFixture(t)
	firstCommand := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "original", ExpectedRevision: 1}
	first, err := store.AdmitCancel(ctx, firstCommand)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "later", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	// Model a segment switch while the prior history is inaccessible. The
	// older action's actual admission remains in that retained history.
	store.mu.Lock()
	b, err := store.load(job.JobTarget)
	if err == nil {
		err = store.withActions(job.JobTarget, func(dir string) error {
			return store.switchUnreadableActionHistory(dir, b, defaultActionHistory, fmt.Errorf("fixture: prior segment unavailable"))
		})
	}
	store.unlockMutation(func() {})
	if err != nil {
		t.Fatal(err)
	}
	progress, err := store.SetAction(ctx, job.JobTarget, firstCommand.CommandID, job.Owner, seam.JobActionRequested, "termination_requested")
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		return os.Remove(actionIndexPath(dir, firstCommand.CommandID))
	}); err != nil {
		t.Fatal(err)
	}
	store = NewStore(h, nil)
	replayed, err := store.AdmitCancel(ctx, firstCommand)
	if err != nil || !replayed.Replayed {
		t.Fatalf("recover original action: %+v, %v", replayed, err)
	}
	if !reflect.DeepEqual(replayed.Action.Receipt, first.Action.Receipt) || replayed.Action.State != progress.State || replayed.Action.ReasonCode != progress.ReasonCode {
		t.Fatalf("receipt or progress changed: %+v", replayed.Action)
	}
	if replayed.Action.ReplayIdentityObservation != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("retained history uncertainty lost: %+v", replayed.Action)
	}
}
