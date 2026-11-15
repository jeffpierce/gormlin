package jobfiles

import (
	"context"
	"errors"
	"sync"
	"testing"
)

// A proven pre-effect contention preserves the original identity but permits
// exactly one retry to reclaim it, including against an old owner preimage.
func TestDAGReplayUnstartedSingleClaimAndNoABA(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	peer, err := Open(s.files, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "retry", RunID: "run", CanonicalRequest: []byte(`{"task":"task"}`)}
	var begin DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, DefaultDAGReplayLimits(), &begin); err != nil {
		t.Fatal(err)
	}
	var released DAGReplayCompletion
	if err := s.ReleaseDAGReplayUnstarted(ctx, begin.Job, &released); err != nil || !released.Committed {
		t.Fatalf("release: %+v %v", released, err)
	}
	job, record, found, err := peer.FindDAGReplay(ctx, req)
	if err != nil || !found || record.Phase != "not_started" || record.Generation != 2 {
		t.Fatalf("released: %+v %v %v", record, found, err)
	}
	if job.ID != released.Attempted.ID {
		t.Fatal("released original identity changed")
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	var wg sync.WaitGroup
	for _, store := range []*Store{s, peer} {
		wg.Add(1)
		go func(store *Store) {
			defer wg.Done()
			<-start
			var claim DAGReplayCompletion
			results <- store.ClaimDAGReplayUnstarted(ctx, job, &claim)
		}(store)
	}
	close(start)
	wg.Wait()
	close(results)
	won, stale := 0, 0
	for err := range results {
		if err == nil {
			won++
		} else if errors.Is(err, ErrFinalizationChanged) {
			stale++
		} else {
			t.Fatalf("claim: %v", err)
		}
	}
	if won != 1 || stale != 1 {
		t.Fatalf("claims: won=%d stale=%d", won, stale)
	}
	var staleRelease DAGReplayCompletion
	if err := s.ReleaseDAGReplayUnstarted(ctx, begin.Job, &staleRelease); !errors.Is(err, ErrFinalizationChanged) || staleRelease.Attempted.ID != "" {
		t.Fatalf("old owner ABA: %+v %v", staleRelease, err)
	}
	_, record, found, err = peer.FindDAGReplay(ctx, req)
	if err != nil || !found || record.Phase != "intent" || record.Generation != 3 {
		t.Fatalf("claimed: %+v %v %v", record, found, err)
	}
}

func TestDAGReplayUnstartedUncertainTransitionReconcilesOriginal(t *testing.T) {
	ctx := context.Background()
	s := newFinalizationStore(t)
	req := DAGReplayRequest{PrincipalID: "principal", CommandID: "cmd", Operation: "retry", RunID: "run", CanonicalRequest: []byte(`{"task":"task"}`)}
	var begin DAGReplayBegin
	if err := s.BeginDAGReplay(ctx, req, DefaultDAGReplayLimits(), &begin); err != nil {
		t.Fatal(err)
	}
	write := s.files.WriteJSON
	s.writeJSON = func(path string, v any) error {
		if err := write(path, v); err != nil {
			return err
		}
		return errors.New("synthetic lost acknowledgement")
	}
	var slot DAGReplayCompletion
	if err := s.ReleaseDAGReplayUnstarted(ctx, begin.Job, &slot); !errors.Is(err, ErrDAGReplayUnconfirmed) || slot.Attempted.ID == "" || slot.Committed {
		t.Fatalf("release: %+v %v", slot, err)
	}
	if _, _, _, err := s.FindDAGReplay(ctx, req); !errors.Is(err, ErrWriteUnconfirmed) {
		t.Fatalf("uncertain transition became replayable: %v", err)
	}
	if err := s.ReconcileDAGReplayWrite(ctx, req); err != nil {
		t.Fatal(err)
	}
	job, record, found, err := s.FindDAGReplay(ctx, req)
	if err != nil || !found || record.Phase != "not_started" || record.Generation != 2 {
		t.Fatalf("original reconciliation: %+v %v %v", record, found, err)
	}
	s.writeJSON = nil
	var claim DAGReplayCompletion
	if err := s.ClaimDAGReplayUnstarted(ctx, job, &claim); err != nil || !claim.Committed {
		t.Fatalf("qualified retry claim: %+v %v", claim, err)
	}
}
