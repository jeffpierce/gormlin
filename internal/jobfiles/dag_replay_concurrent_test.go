package jobfiles

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"
)

func TestDAGReplayWriteGateIsPerRecord(t *testing.T) {
	for _, mode := range []string{"intent_before_placement", "claim_after_placement"} {
		t.Run(mode, func(t *testing.T) {
			ctx := context.Background()
			s := newFinalizationStore(t)
			peer, err := Open(s.files, nil)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			if !s.SameAuthority(peer) {
				t.Fatal("peer must share the live Jobs root")
			}
			req := DAGReplayRequest{PrincipalID: "principal", CommandID: "gated", Operation: "retry", RunID: "run", CanonicalRequest: []byte(`{"task":"task"}`)}
			id := dagReplayID(req.PrincipalID, req.CommandID)
			var released DAGReplayCompletion
			if mode == "claim_after_placement" {
				var begin DAGReplayBegin
				if err := s.BeginDAGReplay(ctx, req, &begin); err != nil || !begin.Created {
					t.Fatalf("prepare intent: %+v %v", begin, err)
				}
				if err := s.ReleaseDAGReplayUnstarted(ctx, begin.Job, &released); err != nil || !released.Committed {
					t.Fatalf("prepare claim: %+v %v", released, err)
				}
			}
			entered, proceed, writerExited := make(chan struct{}), make(chan struct{}), make(chan struct{})
			var once sync.Once
			unblock := func() { once.Do(func() { close(proceed) }) }
			defer func() {
				unblock()
				<-writerExited
			}()
			s.writeJSON = func(path string, v any) error {
				if path != KindFolder(DAGReplayKind)+"/"+id+".json" {
					return fmt.Errorf("unexpected gated write: %s", path)
				}
				if mode == "claim_after_placement" {
					if err := s.files.WriteJSON(path, v); err != nil {
						return err
					}
				}
				close(entered)
				<-proceed
				if mode == "intent_before_placement" {
					return s.files.WriteJSON(path, v)
				}
				return nil
			}
			writerResult := make(chan error, 1)
			go func() {
				defer close(writerExited)
				if mode == "claim_after_placement" {
					var claim DAGReplayCompletion
					err := s.ClaimDAGReplayUnstarted(ctx, released.Attempted, &claim)
					if err == nil && !claim.Committed {
						err = errors.New("claim did not commit")
					}
					writerResult <- err
					return
				}
				var begin DAGReplayBegin
				err := s.BeginDAGReplay(ctx, req, &begin)
				if err == nil && (!begin.Attempted || !begin.Created) {
					err = errors.New("intent did not commit")
				}
				writerResult <- err
			}()
			select {
			case <-entered:
			case err := <-writerResult:
				t.Fatalf("writer exited before the gate: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("writer did not reach the gate")
			}

			changed := req
			changed.CanonicalRequest = []byte(`{"task":"changed"}`)
			if err := localJobFinish(t, func() error {
				for _, query := range []DAGReplayRequest{req, changed} {
					if _, _, found, err := peer.FindDAGReplay(ctx, query); found || !errors.Is(err, ErrFinalizationBusy) {
						return fmt.Errorf("gated lookup: found=%v err=%v", found, err)
					}
				}
				var duplicate DAGReplayBegin
				if err := peer.BeginDAGReplay(ctx, req, &duplicate); !errors.Is(err, ErrFinalizationBusy) || duplicate.Attempted || duplicate.Created {
					return fmt.Errorf("gated duplicate: %+v %v", duplicate, err)
				}
				if mode == "claim_after_placement" {
					var claim DAGReplayCompletion
					if err := peer.ClaimDAGReplayUnstarted(ctx, released.Attempted, &claim); !errors.Is(err, ErrFinalizationBusy) || claim.Attempted.ID != "" || claim.Committed {
						return fmt.Errorf("gated claim: %+v %v", claim, err)
					}
				}
				other := req
				other.CommandID = "other"
				var begin DAGReplayBegin
				if err := peer.BeginDAGReplay(ctx, other, &begin); err != nil || !begin.Created {
					return fmt.Errorf("other ledger write: %+v %v", begin, err)
				}
				if _, _, found, err := peer.FindDAGReplay(ctx, other); err != nil || !found {
					return fmt.Errorf("other ledger read: found=%v err=%v", found, err)
				}
				if err := peer.Write(Job{ID: "ordinary", Kind: "test", State: StateDone}); err != nil {
					return err
				}
				_, err := peer.Read("ordinary")
				return err
			}); err != nil {
				t.Fatal(err)
			}
			unblock()
			select {
			case err := <-writerResult:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("writer did not finish")
			}
			if _, record, found, err := peer.FindDAGReplay(ctx, req); err != nil || !found || record.Phase != "intent" {
				t.Fatalf("committed intent: %+v %v %v", record, found, err)
			}
			if _, _, _, err := peer.FindDAGReplay(ctx, changed); !errors.Is(err, ErrDAGReplayConflict) {
				t.Fatalf("proved different request: %v", err)
			}
		})
	}
}
