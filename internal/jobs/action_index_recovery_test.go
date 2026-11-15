package jobs

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDamagedActionIndexRequiresProvenIdentity(t *testing.T) {
	ctx := context.Background()
	h, store, job := actionFixture(t)
	first := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "first", ExpectedRevision: 1}
	admitted, err := store.AdmitCancel(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "second", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	damaged := []byte("{damaged-index")
	var dir string
	err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(path string) error {
		dir = path
		return os.WriteFile(actionIndexPath(dir, first.CommandID), damaged, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	store = NewStore(h, nil)
	replayed, err := store.AdmitCancel(ctx, first)
	if err != nil || !replayed.Replayed || !reflect.DeepEqual(replayed.Action.Receipt, admitted.Action.Receipt) {
		t.Fatalf("recover exact receipt: %+v, %v", replayed, err)
	}
	entries, err := os.ReadDir(filepath.Join(dir, "index-damage"))
	if err != nil || len(entries) != 1 {
		t.Fatalf("preserved index: %v, %v", entries, err)
	}
	copy, err := os.ReadFile(filepath.Join(dir, "index-damage", entries[0].Name()))
	if err != nil || string(copy) != string(damaged) {
		t.Fatalf("damaged bytes changed: %q, %v", copy, err)
	}
	unknown := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "unknown", ExpectedRevision: 1}
	if err := os.WriteFile(actionIndexPath(dir, unknown.CommandID), damaged, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.AdmitCancel(ctx, unknown); err == nil {
		t.Fatal("admitted a command with unresolved damaged index")
	}
	copy, err = os.ReadFile(actionIndexPath(dir, unknown.CommandID))
	if err != nil || string(copy) != string(damaged) {
		t.Fatalf("unresolved evidence changed: %q, %v", copy, err)
	}
}

func TestOversizedActionIndexUsesSeparateProgress(t *testing.T) {
	ctx := context.Background()
	h, store, job := actionFixture(t)
	command := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "original", ExpectedRevision: 1}
	admitted, err := store.AdmitCancel(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	var dir string
	err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(path string) error {
		dir = path
		f, err := os.Create(actionIndexPath(dir, command.CommandID))
		if err != nil {
			return err
		}
		if err = f.Truncate(filestore.MaxLineBytes + 1); err != nil {
			f.Close()
			return err
		}
		return f.Close()
	})
	if err != nil {
		t.Fatal(err)
	}
	store = NewStore(h, nil)
	replayed, err := store.AdmitCancel(ctx, command)
	if err != nil || !replayed.Replayed || !reflect.DeepEqual(replayed.Action.Receipt, admitted.Action.Receipt) || replayed.Action.ProgressObservation != seam.JobProgressPriorUnknown {
		t.Fatalf("recover exact receipt with progress uncertainty: %+v, %v", replayed, err)
	}
	info, err := os.Stat(actionIndexPath(dir, command.CommandID))
	if err != nil || info.Size() != filestore.MaxLineBytes+1 {
		t.Fatalf("oversized evidence changed: %v, %v", info, err)
	}
	if _, err := os.Stat(actionRecoveredIndexPath(dir, command.CommandID)); err != nil {
		t.Fatalf("independent progress index: %v", err)
	}
	store = NewStore(h, nil)
	replayed, err = store.AdmitCancel(ctx, command)
	if err != nil || replayed.Action.ProgressObservation != seam.JobProgressPriorUnknown {
		t.Fatalf("restart lost observation: %+v, %v", replayed, err)
	}
	if _, err := store.SetAction(ctx, job.JobTarget, command.CommandID, job.Owner, seam.JobActionRequested, "requested"); err == nil {
		t.Fatal("advanced action with unknown prior progress")
	}
	if _, err := store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "new", ExpectedRevision: 1}); err != nil {
		t.Fatalf("independent control blocked: %v", err)
	}
}
