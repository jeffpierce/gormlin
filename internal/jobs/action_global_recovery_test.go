package jobs

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A torn record from a different job must not stop a new control when the
// durable index and saved anchor prove the only missing byte. The damaged
// job's command still conflicts on another target after recovery.
func TestGlobalActionKeyRecoversOtherJobTornTail(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	start := func(id string) seam.JobRecord {
		t.Helper()
		admission, err := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{
			OperationID: seam.OpaqueID(id), ToolCallID: seam.OpaqueID("tool-" + id), PrincipalID: "p", HostID: "host",
		}})
		if err != nil {
			t.Fatal(err)
		}
		return admission.Job
	}
	first, second := start("first"), start("second")
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "host"}}
	command := seam.JobCancelCommand{JobTarget: first.JobTarget, CommandID: "retained-key", Actor: actor}
	if _, err = s.AdmitCancel(ctx, command); err != nil {
		t.Fatal(err)
	}
	var torn []byte
	if err = h.Jobs.WithSidecarPath(string(first.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		path := filepath.Join(dir, "history.jsonl")
		var readErr error
		torn, readErr = os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		if len(torn) == 0 || torn[len(torn)-1] != '\n' {
			t.Fatal("fixture lacks committed record terminator")
		}
		return os.Truncate(path, int64(len(torn)-1))
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: second.JobTarget, CommandID: "new-key", Actor: actor}); err != nil {
		t.Fatalf("unrelated control could not recover proven tail: %v", err)
	}
	if err = h.Jobs.WithSidecarPath(string(first.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		got, err := os.ReadFile(filepath.Join(dir, "history.jsonl"))
		if err != nil {
			return err
		}
		if string(got) != string(torn) {
			t.Fatalf("recovery changed retained history: got %q, want %q", got, torn)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: second.JobTarget, CommandID: "retained-key", Actor: actor}); err == nil {
		t.Fatal("recovery lost the retained cross-target replay conflict")
	}
}

// An unavailable unrelated history cannot prevent this target's control. If
// the hidden evidence later proves a key collision, replay returns this exact
// saved receipt and reports the conflict without repeating the effect.
func TestGlobalActionUnknownPreservesControlAndReportsLaterConflict(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	start := func(id string) seam.JobRecord {
		t.Helper()
		a, err := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{
			OperationID: seam.OpaqueID(id), ToolCallID: seam.OpaqueID("tool-" + id), PrincipalID: "p", HostID: "host",
		}})
		if err != nil {
			t.Fatal(err)
		}
		return a.Job
	}
	first, second, third := start("first"), start("second"), start("third")
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "host"}}
	previous, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: first.JobTarget, CommandID: "shared-key", Actor: actor})
	if err != nil {
		t.Fatal(err)
	}
	// The current job-file anchor names a later command. It cannot prove or
	// disprove this earlier key while both its index and history are unreadable.
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: first.JobTarget, CommandID: "later-key", Actor: actor}); err != nil {
		t.Fatal(err)
	}
	var historyPath, indexPath string
	if err = h.Jobs.WithSidecarPath(string(first.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		historyPath = filepath.Join(dir, "history.jsonl")
		indexPath = actionIndexPath(dir, "shared-key")
		if err := os.Rename(historyPath, historyPath+".unavailable"); err != nil {
			return err
		}
		return os.Rename(indexPath, indexPath+".unavailable")
	}); err != nil {
		t.Fatal(err)
	}
	currentCommand := seam.JobCancelCommand{JobTarget: second.JobTarget, CommandID: "shared-key", Actor: actor}
	current, err := s.AdmitCancel(ctx, currentCommand)
	if err != nil || current.Replayed || !slices.Contains(current.Action.Receipt.ReplayIdentityUncertainties, seam.JobReplayPriorGlobalUnknown) {
		t.Fatalf("qualified new control = %+v, %v", current, err)
	}
	s = NewStore(h, nil)
	replay, err := s.AdmitCancel(ctx, currentCommand)
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != current.Action.Receipt.ReceiptID ||
		!slices.Contains(replay.Action.Receipt.ReplayIdentityUncertainties, seam.JobReplayPriorGlobalUnknown) {
		t.Fatalf("unknown replay lost original receipt: %+v, %v", replay, err)
	}
	if err = h.Jobs.WithSidecarPath(string(first.JobID), jobfiles.CommandActionsExt, func(_ string) error {
		if err := os.Rename(historyPath+".unavailable", historyPath); err != nil {
			return err
		}
		return os.Rename(indexPath+".unavailable", indexPath)
	}); err != nil {
		t.Fatal(err)
	}
	replay, err = s.AdmitCancel(ctx, currentCommand)
	if err != nil || !replay.Replayed || replay.Action.Receipt.ReceiptID != current.Action.Receipt.ReceiptID ||
		replay.Action.ReplayIdentityObservation != seam.JobReplayPriorConflict {
		t.Fatalf("later conflict not reported on exact replay: %+v, %v", replay, err)
	}
	page, err := s.ActionPage(ctx, second.JobTarget, "", 10)
	if err != nil || len(page.Actions) != 1 || page.Actions[0].ReplayIdentityObservation != seam.JobReplayPriorConflict {
		t.Fatalf("conflict missing from retained history: %+v, %v", page, err)
	}
	old, found, err := s.FindAction(ctx, first.JobTarget, "shared-key")
	if err != nil || !found || old.Receipt.ReceiptID != previous.Action.Receipt.ReceiptID {
		t.Fatalf("prior receipt was not retained: %+v, %v", old, err)
	}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: third.JobTarget, CommandID: "shared-key", Actor: actor}); err == nil {
		t.Fatal("known prior collision admitted a third control")
	}
}

// A damaged later suffix cannot erase a key already proven by a valid prefix.
func TestGlobalActionValidPrefixConflictSurvivesOpaqueTail(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	makeJob := func(id string) seam.JobRecord {
		t.Helper()
		job, err := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{OperationID: seam.OpaqueID(id), ToolCallID: "tool", PrincipalID: "p", HostID: "host"}})
		if err != nil {
			t.Fatal(err)
		}
		return job.Job
	}
	first, second := makeJob("first"), makeJob("second")
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "host"}}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: first.JobTarget, CommandID: "known-key", Actor: actor}); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.WithSidecarPath(string(first.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		if err := os.Remove(actionIndexPath(dir, "known-key")); err != nil {
			return err
		}
		f, err := os.OpenFile(filepath.Join(dir, "history.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.WriteString("{")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: second.JobTarget, CommandID: "known-key", Actor: actor}); err == nil {
		t.Fatal("opaque suffix hid a conflict already proven by the valid prefix")
	}
}

// A quarantined opaque suffix stays unknown even when its retained valid
// prefix no longer contains the corruption and the new key is not found.
func TestGlobalActionQuarantinedOtherTailStaysUnknown(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	makeJob := func(id string) seam.JobRecord {
		t.Helper()
		job, err := s.Admit(ctx, seam.JobStartIntent{Producer: seam.JobProducer{OperationID: seam.OpaqueID(id), ToolCallID: "tool", PrincipalID: "p", HostID: "host"}})
		if err != nil {
			t.Fatal(err)
		}
		return job.Job
	}
	first, second := makeJob("first"), makeJob("second")
	actor := seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "host"}}
	if _, err = s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: first.JobTarget, CommandID: "old", Actor: actor}); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.WithSidecarPath(string(first.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		f, err := os.OpenFile(filepath.Join(dir, "history.jsonl"), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}
		defer f.Close()
		_, err = f.WriteString("{")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	result, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: second.JobTarget, CommandID: "new", Actor: actor})
	if err != nil || !slices.Contains(result.Action.Receipt.ReplayIdentityUncertainties, seam.JobReplayPriorGlobalUnknown) {
		t.Fatalf("unresolved suffix was presented as complete: %+v, %v", result, err)
	}
	page, err := s.ActionPage(ctx, first.JobTarget, "", 10)
	if err != nil || page.IncompleteReason != seam.JobReplayPriorTargetUnknown {
		t.Fatalf("quarantined history was presented as complete: %+v, %v", page, err)
	}
}
