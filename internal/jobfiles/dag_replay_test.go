package jobfiles

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestDAGReplayExactResultAndProtection(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "create", RunID: "original-run", CanonicalRequest: []byte(`{"title":"original"}`)}
	var first DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, &first); err != nil || !first.Created || !first.Attempted {
		t.Fatalf("intent: %+v %v", first, err)
	}
	var result DAGReplayCompletion
	if err := s.CompleteDAGReplay(ctx, first.Job, DAGReplayResult{CanonicalResult: []byte(`{"receipt":"original"}`)}, &result); err != nil || !result.Committed {
		t.Fatalf("complete: %+v %v", result, err)
	}
	retry := req
	retry.RunID = "newly-proposed-run"
	job, record, ok, err := s.FindDAGReplay(ctx, retry)
	if err != nil || !ok || record.RunID != "original-run" || string(record.CanonicalResult) != `{"receipt":"original"}` {
		t.Fatalf("replay: %+v %v %v", record, ok, err)
	}
	retry.CanonicalRequest = []byte(`{"title":"changed"}`)
	if _, _, _, err := s.FindDAGReplay(ctx, retry); !errors.Is(err, ErrDAGReplayConflict) {
		t.Fatalf("changed retry: %v", err)
	}
	retry.Operation = "unsupported"
	if _, _, _, err := s.FindDAGReplay(ctx, retry); !errors.Is(err, ErrDAGReplayConflict) {
		t.Fatalf("changed unsupported action did not conflict: %v", err)
	}
	if err := s.Delete(job.ID, "operator"); !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("delete replay evidence: %v", err)
	}
	if err := s.Write(job); !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("replace replay evidence: %v", err)
	}
	if err := s.WriteSidecar(job.ID, LogExt, "bad"); !errors.Is(err, ErrKindOwnerRequired) {
		t.Fatalf("mutate replay sidecar: %v", err)
	}
	visible, err := s.List("")
	if err != nil || len(visible) != 0 {
		t.Fatalf("internal fact visible in job list: %+v %v", visible, err)
	}
}

func TestDAGReplayFailedIntentWriteStillHoldsARepeat(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	peer, err := Open(s.files, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("synthetic lost acknowledgement")
	}
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "cancel", RunID: "run", CanonicalRequest: []byte(`{"target":"run"}`)}
	var slot DAGReplayBegin
	err = s.BeginDAGReplay(ctx, req, &slot)
	if err == nil || !slot.Attempted || slot.Created || slot.Job.ID == "" {
		t.Fatalf("unconfirmed intent: %+v %v", slot, err)
	}
	// The intent landed on disk before the lost acknowledgement: a repeat of the same command
	// id reads it and is held (never run again). Nothing waits to be resolved.
	_, record, ok, err := peer.FindDAGReplay(ctx, req)
	if err != nil || !ok || record.Phase != "intent" {
		t.Fatalf("landed intent must hold a repeat: %+v %v %v", record, ok, err)
	}
	changed := req
	changed.CanonicalRequest = []byte(`{"target":"other"}`)
	if _, _, _, err = peer.FindDAGReplay(ctx, changed); !errors.Is(err, ErrDAGReplayConflict) {
		t.Fatalf("a different request under the same command id: %v", err)
	}
}

// Deleting a DAG run is never held by its command records: the record outlives the run, and
// neither an unsettled one nor an unreadable file elsewhere in the jobs home refuses the delete.
func TestDAGReplayRunDeletionIsNeverHeldByUnsettledOrUnreadableRecords(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	for _, id := range []string{"run", "run2"} {
		if err := s.Write(Job{ID: id, Kind: "dag", State: StateDone}); err != nil {
			t.Fatal(err)
		}
	}
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "stop_run", RunID: "run", CanonicalRequest: []byte(`{"run":"run"}`)}
	var begin DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, &begin); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("run", "operator"); err != nil {
		t.Fatalf("an unsettled command held the run: %v", err)
	}
	if _, record, found, err := s.FindDAGReplay(ctx, req); err != nil || !found || record.Phase != "intent" {
		t.Fatalf("deleted run lost its command record: %+v %v %v", record, found, err)
	}
	var unstarted DAGReplayCompletion
	if err := s.ReleaseDAGReplayUnstarted(ctx, begin.Job, &unstarted); err != nil {
		t.Fatal(err)
	}
	var claimed DAGReplayCompletion
	if err := s.ClaimDAGReplayUnstarted(ctx, unstarted.Attempted, &claimed); err != nil {
		t.Fatal(err)
	}
	var done DAGReplayCompletion
	if err := s.CompleteDAGReplay(ctx, claimed.Attempted, DAGReplayResult{CanonicalResult: []byte(`{"receipt":"original"}`)}, &done); err != nil {
		t.Fatal(err)
	}
	if err := s.files.WriteJSON(KindFolder("command")+"/junk.json", map[string]string{"id": "someone-else"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("run2", "operator"); err != nil {
		t.Fatalf("an unreadable file elsewhere held a run deletion: %v", err)
	}
	if _, record, found, err := s.FindDAGReplay(ctx, req); err != nil || !found || record.Phase != "result" {
		t.Fatalf("command record lost: %+v %v %v", record, found, err)
	}
}
func TestDAGReplayArchiveVisibilityPreservesStrictCorruption(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "cancel", RunID: "run", CanonicalRequest: []byte(`{"run":"run"}`)}
	var begin DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, &begin); err != nil {
		t.Fatal(err)
	}
	// Simulate an already-retained archived replay fact; generic archive is
	// intentionally prohibited, but strict recovery must still see it.
	if err := s.files.Move(KindFolder(DAGReplayKind)+"/"+begin.Job.ID+".json", KindArchiveFolder(DAGReplayKind)+"/"+begin.Job.ID+".json"); err != nil {
		t.Fatal(err)
	}
	rows := 0
	_, err := s.ScanArchived(ctx, func(_ Job, _ string, itemErr error) error {
		if itemErr != nil {
			t.Fatal(itemErr)
		}
		rows++
		return nil
	})
	if err != nil || rows != 0 {
		t.Fatalf("internal fact appeared as archive row: %d %v", rows, err)
	}
	_, record, found, err := s.FindDAGReplay(ctx, req)
	if err != nil || !found || record.Phase != "intent" {
		t.Fatalf("archived replay lookup: %+v %v %v", record, found, err)
	}
	var completion DAGReplayCompletion
	if err := s.CompleteDAGReplay(ctx, begin.Job, DAGReplayResult{CanonicalResult: []byte(`{}`)}, &completion); !errors.Is(err, ErrFinalizationChanged) || completion.Attempted.ID != "" {
		t.Fatalf("archived preimage replaced: %+v %v", completion, err)
	}
	activePath := KindFolder(DAGReplayKind) + "/" + begin.Job.ID + ".json"
	if err := s.files.WriteJSON(activePath, begin.Job); err != nil {
		t.Fatal(err)
	}
	if _, _, found, err := s.FindDAGReplay(ctx, req); err == nil || IsMissing(err) || found {
		t.Fatalf("ambiguous placement: found=%v err=%v", found, err)
	}
	var duplicate DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, &duplicate); err == nil || duplicate.Attempted {
		t.Fatalf("ambiguous create: %+v %v", duplicate, err)
	}
	if err := s.files.Remove(activePath); err != nil {
		t.Fatal(err)
	}
	broken := begin.Job
	broken.Body = []byte(`{"version":1,"invalid":true}`)
	if err := s.files.WriteJSON(KindArchiveFolder(DAGReplayKind)+"/"+broken.ID+".json", broken); err != nil {
		t.Fatal(err)
	}
	var observed error
	_, err = s.ScanArchived(ctx, func(_ Job, _ string, itemErr error) error { observed = itemErr; return nil })
	if err != nil || !errors.Is(observed, ErrDAGReplayUnconfirmed) {
		t.Fatalf("corrupt internal fact hidden: %v %v", observed, err)
	}
	if _, _, _, err = s.FindDAGReplay(ctx, req); !errors.Is(err, ErrDAGReplayUnconfirmed) {
		t.Fatalf("corrupt replay history treated as absence: %v", err)
	}
}

func TestDAGReplayPanickedReplacementRetainsAttempt(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "create", RunID: "run", CanonicalRequest: []byte(`{}`)}
	var begin DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, &begin); err != nil || !begin.Created {
		t.Fatalf("intent: %+v %v", begin, err)
	}
	var observed Job
	var observeErr error
	stop := s.ObserveChanges(func(kind string) {
		if kind == DAGReplayKind {
			observed, _, _, observeErr = s.FindDAGReplay(ctx, req)
		}
	})
	defer stop()

	panicCause := errors.New("synthetic panic after replacement")
	s.writeJSON = func(path string, v any) error {
		if err := s.files.WriteJSON(path, v); err != nil {
			return err
		}
		panic(panicCause)
	}
	var slot DAGReplayCompletion
	if err := localJobFinish(t, func() (err error) {
		defer func() {
			if cause := recover(); cause != panicCause {
				err = ErrDAGReplayUnconfirmed
			}
		}()
		return s.CompleteDAGReplay(ctx, begin.Job, DAGReplayResult{CanonicalResult: []byte(`{}`)}, &slot)
	}); err != nil {
		t.Fatal(err)
	}
	if slot.Attempted.ID == "" || slot.Committed || observeErr != nil || !reflect.DeepEqual(observed, slot.Attempted) {
		t.Fatalf("panic readback from notification: attempted=%s committed=%v observed=%s err=%v",
			slot.Attempted.ID, slot.Committed, observed.ID, observeErr)
	}
}

func TestDAGReplayCannotReuseRetiredID(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "create", CanonicalRequest: []byte(`{}`)}
	id := dagReplayID(req.PrincipalID, req.CommandID)
	if err := s.Write(Job{ID: id, Kind: "test", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete(id, "test"); err != nil {
		t.Fatal(err)
	}
	var begin DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, &begin); !errors.Is(err, errReplayRetired) || begin.Attempted {
		t.Fatalf("retired intent: attempted=%v err=%v", begin.Attempted, err)
	}
}
