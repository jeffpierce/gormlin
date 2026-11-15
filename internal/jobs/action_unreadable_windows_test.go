//go:build windows

package jobs

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

func TestUnreadableActionHistoryUsesQualifiedSeparateSegment(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	firstCommand := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "first", ExpectedRevision: 1}
	first, err := s.AdmitCancel(ctx, firstCommand)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "second", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ActionPage(ctx, job.JobTarget, "", 1)
	if err != nil || page.NextCursor == "" {
		t.Fatalf("initial page: %+v %v", page, err)
	}
	var path string
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error { path = filepath.Join(dir, defaultActionHistory); return nil }); err != nil {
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
	newCommand := seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "new", ExpectedRevision: 1}
	newAction, admissionErr := s.AdmitCancel(ctx, newCommand)
	if err = windows.CloseHandle(handle); err != nil {
		t.Fatal(err)
	}
	if admissionErr != nil {
		t.Fatalf("unreadable prior history blocked new control: %v", admissionErr)
	}
	if len(newAction.Action.Receipt.ReplayIdentityUncertainties) == 0 || newAction.Action.Receipt.ReplayIdentityUncertainties[0] != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("missing prior target qualifier: %+v", newAction.Action.Receipt)
	}
	after, err := os.ReadFile(path)
	if err != nil || !reflect.DeepEqual(original, after) {
		t.Fatalf("prior history changed: %v", err)
	}
	if older, err := s.ActionPage(ctx, job.JobTarget, page.NextCursor, 1); err != nil || len(older.Actions) != 1 || !reflect.DeepEqual(older.Actions[0].Receipt, first.Action.Receipt) {
		t.Fatalf("reachable old cursor did not preserve receipt: %+v %v", older, err)
	}
	latest, err := s.ActionPage(ctx, job.JobTarget, "", 10)
	if err != nil || latest.IncompleteReason != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("history not qualified: %+v %v", latest, err)
	}
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		return os.Remove(actionIndexPath(dir, firstCommand.CommandID))
	}); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	replay, err := s.AdmitCancel(ctx, firstCommand)
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != first.Action.Receipt.ReceiptID {
		t.Fatalf("old receipt changed after reopen: %+v %v", replay, err)
	}
	if replay.Action.ReplayIdentityObservation != seam.JobReplayPriorTargetUnknown && replay.Action.ReplayIdentityObservation != seam.JobReplayPriorTargetAndGlobalUnknown {
		t.Fatalf("recovered receipt omitted target uncertainty: %+v", replay.Action)
	}
	s = NewStore(h, nil)
	again, err := s.AdmitCancel(ctx, firstCommand)
	if err != nil || !again.Replayed || !reflect.DeepEqual(again.Action.Receipt, first.Action.Receipt) || again.Action.ReplayIdentityObservation != replay.Action.ReplayIdentityObservation {
		t.Fatalf("recovered receipt did not survive second reopen: %+v %v", again, err)
	}
	newReplay, err := s.AdmitCancel(ctx, newCommand)
	if err != nil || !newReplay.Replayed || newReplay.Action.Receipt.ReceiptID != newAction.Action.Receipt.ReceiptID {
		t.Fatalf("new receipt changed after reopen: %+v %v", newReplay, err)
	}
}
