package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
)

func TestDAGReplayExactResultAndProtection(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "create", RunID: "original-run", CanonicalRequest: []byte(`{"title":"original"}`)}
	var first DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, DefaultDAGReplayLimits(), &first); err != nil || !first.Created || !first.Attempted {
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

func TestDAGReplayCapacityAtomicAcrossPeers(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	peer, err := Open(s.files, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	limits := DefaultDAGReplayLimits()
	limits.MaxRecords = 1
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for i, store := range []*Store{s, peer} {
		wg.Add(1)
		go func(i int, store *Store) {
			defer wg.Done()
			<-start
			var slot DAGReplayBegin
			err := store.BeginDAGReplay(ctx, DAGReplayRequest{PrincipalID: "principal", CommandID: fmt.Sprintf("cmd-%d", i), Operation: "stop_run", RunID: "run", CanonicalRequest: []byte(`{"target":"run"}`)}, limits, &slot)
			results <- err
		}(i, store)
	}
	close(start)
	wg.Wait()
	close(results)
	success, capacity := 0, 0
	for err := range results {
		if err == nil {
			success++
		} else if errors.Is(err, ErrDAGReplayCapacity) {
			capacity++
		} else {
			t.Fatalf("unexpected admission: %v", err)
		}
	}
	if success != 1 || capacity != 1 {
		t.Fatalf("success %d capacity %d", success, capacity)
	}
}

func TestDAGReplayUnconfirmedIntentDoesNotRetry(t *testing.T) {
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
	err = s.BeginDAGReplay(ctx, req, DefaultDAGReplayLimits(), &slot)
	if !errors.Is(err, ErrDAGReplayUnconfirmed) || !slot.Attempted || slot.Created || slot.Job.ID == "" {
		t.Fatalf("unconfirmed intent: %+v %v", slot, err)
	}
	if _, _, _, err = peer.FindDAGReplay(ctx, req); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("read bypassed original uncertain write: %v", err)
	}
	changed := req
	changed.CanonicalRequest = []byte(`{"target":"other"}`)
	if err := peer.ReconcileDAGReplayWrite(ctx, changed); !errors.Is(err, ErrDAGReplayUnconfirmed) {
		t.Fatalf("different request claimed original: %v", err)
	}
	if err := peer.ReconcileDAGReplayWrite(ctx, req); err != nil {
		t.Fatal(err)
	}
	_, record, ok, err := peer.FindDAGReplay(ctx, req)
	if err != nil || !ok || record.Phase != "intent" {
		t.Fatalf("reconciled intent must stay held: %+v %v %v", record, ok, err)
	}
}

func TestDAGReplayBlocksRunDeletionUntilSettledAndSurvivesDeletion(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "run", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "stop_run", RunID: "run", CanonicalRequest: []byte(`{"run":"run"}`)}
	var begin DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, DefaultDAGReplayLimits(), &begin); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("run", "operator"); !errors.Is(err, ErrDAGReplayUnconfirmed) {
		t.Fatalf("unsettled command allowed deletion: %v", err)
	}
	var unstarted DAGReplayCompletion
	if err := s.ReleaseDAGReplayUnstarted(ctx, begin.Job, &unstarted); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("run", "operator"); !errors.Is(err, ErrDAGReplayUnconfirmed) {
		t.Fatalf("unstarted command lost its target: %v", err)
	}
	var claimed DAGReplayCompletion
	if err := s.ClaimDAGReplayUnstarted(ctx, unstarted.Attempted, &claimed); err != nil {
		t.Fatal(err)
	}
	var done DAGReplayCompletion
	if err := s.CompleteDAGReplay(ctx, claimed.Attempted, DAGReplayResult{CanonicalResult: []byte(`{"receipt":"original"}`)}, &done); err != nil {
		t.Fatal(err)
	}
	if err := s.Delete("run", "operator"); err != nil {
		t.Fatalf("settled run deletion: %v", err)
	}
	_, record, found, err := s.FindDAGReplay(ctx, req)
	if err != nil || !found || record.Phase != "result" {
		t.Fatalf("deleted run lost replay fact: %+v %v %v", record, found, err)
	}
}

func TestDAGReplayRaisedLimitAllowsNewAdmissionWithoutEviction(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	limits := DefaultDAGReplayLimits()
	limits.MaxRecords = 1
	first := DAGReplayRequest{PrincipalID: "principal", CommandID: "one", Operation: "cancel", RunID: "run", CanonicalRequest: []byte(`{"cmd":"one"}`)}
	var original DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, first, limits, &original); err != nil {
		t.Fatal(err)
	}
	second := first
	second.CommandID, second.CanonicalRequest = "two", []byte(`{"cmd":"two"}`)
	var next DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, second, limits, &next); !errors.Is(err, ErrDAGReplayCapacity) || next.Attempted {
		t.Fatalf("full capacity: %+v %v", next, err)
	}
	limits.MaxRecords = 2
	if err := s.BeginDAGReplay(ctx, second, limits, &next); err != nil || !next.Created {
		t.Fatalf("raised capacity: %+v %v", next, err)
	}
	_, record, found, err := s.FindDAGReplay(ctx, first)
	if err != nil || !found || record.CommandID != "one" {
		t.Fatalf("original identity lost: %+v %v %v", record, found, err)
	}
}

func TestDAGReplayArchiveVisibilityPreservesStrictCorruption(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "cancel", RunID: "run", CanonicalRequest: []byte(`{"run":"run"}`)}
	var begin DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, DefaultDAGReplayLimits(), &begin); err != nil {
		t.Fatal(err)
	}
	// Simulate an already-retained archived replay fact; generic archive is
	// intentionally prohibited, but strict recovery must still see it.
	if err := s.files.Move(Folder+"/"+begin.Job.ID+".json", ArchiveFolder+"/"+begin.Job.ID+".json"); err != nil {
		t.Fatal(err)
	}
	rows := 0
	_, err := s.ScanArchived(ctx, func(_ Job, itemErr error) error {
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
	broken := begin.Job
	broken.Body = []byte(`{"version":1,"invalid":true}`)
	if err := s.files.WriteJSON(ArchiveFolder+"/"+broken.ID+".json", broken); err != nil {
		t.Fatal(err)
	}
	var observed error
	_, err = s.ScanArchived(ctx, func(_ Job, itemErr error) error { observed = itemErr; return nil })
	if err != nil || !errors.Is(observed, ErrDAGReplayUnconfirmed) {
		t.Fatalf("corrupt internal fact hidden: %v %v", observed, err)
	}
	if _, _, _, err = s.FindDAGReplay(ctx, req); !errors.Is(err, ErrDAGReplayUnconfirmed) {
		t.Fatalf("corrupt replay history treated as absence: %v", err)
	}
}

func TestDAGReplayRunDeletionHoldsUnconfirmedMissingIntent(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	if err := s.Write(Job{ID: "run", Kind: "dag", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	s.writeJSON = func(string, any) error { return errors.New("synthetic unconfirmed intent write") }
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "stop_run", RunID: "run", CanonicalRequest: []byte(`{"run":"run"}`)}
	var slot DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, DefaultDAGReplayLimits(), &slot); !errors.Is(err, ErrDAGReplayUnconfirmed) || !slot.Attempted {
		t.Fatalf("intent: %+v %v", slot, err)
	}
	if err := s.Delete("run", "operator"); !errors.Is(err, ErrDAGReplayUnconfirmed) {
		t.Fatalf("missing uncertain intent allowed deletion: %v", err)
	}
}
