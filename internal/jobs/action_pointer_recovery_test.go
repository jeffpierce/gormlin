package jobs

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCorruptActionPointerRetainsEvidenceAndControl(t *testing.T) {
	ctx := context.Background()
	h, store, job := actionFixture(t)
	firstCommand := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "before-pointer-damage", ExpectedRevision: 1}
	first, err := store.AdmitCancel(ctx, firstCommand)
	if err != nil {
		t.Fatal(err)
	}
	var dir string
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(path string) error {
		dir = path
		// An orphan segment prepared before a failed pointer publication is not
		// evidence that it ever became the active segment.
		orphan := "history-segment-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.jsonl"
		if err := os.WriteFile(filepath.Join(path, orphan), []byte("orphan data"), 0o600); err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(path, originalActionPointer), []byte("{broken pointer"), 0o600)
	}); err != nil {
		t.Fatal(err)
	}
	secondCommand := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "after-pointer-damage", ExpectedRevision: 1}
	second, err := store.AdmitCancel(ctx, secondCommand)
	if err != nil {
		t.Fatalf("new control after corrupt pointer: %v", err)
	}
	if len(second.Action.Receipt.ReplayIdentityUncertainties) == 0 || second.Action.Receipt.ReplayIdentityUncertainties[0] != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("missing target uncertainty: %+v", second.Action.Receipt)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, originalActionPointer)); err != nil || string(raw) != "{broken pointer" {
		t.Fatalf("old pointer was changed: %q %v", raw, err)
	}
	name, err := actionHistoryName(dir)
	if err != nil || name == "history-segment-aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.jsonl" {
		t.Fatalf("orphan became active: %s %v", name, err)
	}
	store = NewStore(h, nil)
	replay, err := store.AdmitCancel(ctx, firstCommand)
	if err != nil || !replay.Replayed || !reflect.DeepEqual(replay.Action.Receipt, first.Action.Receipt) {
		t.Fatalf("old exact receipt lost: %+v %v", replay, err)
	}
	// A later corrupted generation is also preserved; the next immutable
	// generation is independent rather than overwriting the damaged file.
	pointer, generation, err := latestActionPointer(dir)
	if err != nil || generation != 1 {
		t.Fatalf("first generation: %s %d %v", pointer, generation, err)
	}
	if err = os.WriteFile(filepath.Join(dir, pointer), []byte("{broken generation"), 0o600); err != nil {
		t.Fatal(err)
	}
	thirdCommand := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "after-generation-damage", ExpectedRevision: 1}
	third, err := store.AdmitCancel(ctx, thirdCommand)
	if err != nil {
		t.Fatalf("new control after corrupt generation: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(dir, pointer)); err != nil || string(raw) != "{broken generation" {
		t.Fatalf("prior generation changed: %q %v", raw, err)
	}
	store = NewStore(h, nil)
	for _, expected := range []struct {
		command seam.JobCancelCommand
		receipt seam.JobActionReceipt
	}{{secondCommand, second.Action.Receipt}, {thirdCommand, third.Action.Receipt}} {
		got, err := store.AdmitCancel(ctx, expected.command)
		if err != nil || !got.Replayed || !reflect.DeepEqual(got.Action.Receipt, expected.receipt) {
			t.Fatalf("reopen replay for %s: %+v %v", expected.command.CommandID, got, err)
		}
	}
}
