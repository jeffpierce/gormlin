//go:build windows

package jobs

import (
	"context"
	"os"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func TestLockedActionIndexUsesSeparateProgress(t *testing.T) {
	ctx := context.Background()
	h, store, job := actionFixture(t)
	command := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "locked", ExpectedRevision: 1}
	admitted, err := store.AdmitCancel(ctx, command)
	if err != nil {
		t.Fatal(err)
	}
	var path string
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error { path = actionIndexPath(dir, command.CommandID); return nil }); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	store = NewStore(h, nil)
	replayed, replayErr := store.AdmitCancel(ctx, command)
	_, newErr := store.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "new", ExpectedRevision: 1})
	if err = windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	if replayErr != nil || !replayed.Replayed || !reflect.DeepEqual(replayed.Action.Receipt, admitted.Action.Receipt) || replayed.Action.ProgressObservation != seam.JobProgressPriorUnknown {
		t.Fatalf("locked index replay: %+v %v", replayed, replayErr)
	}
	if newErr != nil {
		t.Fatalf("distinct command blocked: %v", newErr)
	}
	after, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(original, after) {
		t.Fatalf("locked index changed: %v", err)
	}
}
