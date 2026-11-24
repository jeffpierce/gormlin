package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type owedCase struct {
	name     string
	mutate   func(b *body)
	owed     bool
	preserve bool // the delete fence has a result to protect (so it never passes the job silently)
}

func owedFixture() body {
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	parent := seam.JobParent{Conversation: seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"}}
	result := seam.JobTerminalResult{SchemaVersion: seam.JobTerminalResultSchema, Source: target, SourceReceiptID: "receipt", WaiterID: "waiter", Parent: parent, Outcome: seam.JobSucceeded}
	return body{Record: seam.JobRecord{JobTarget: target, ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobSucceeded}, Waiter: &seam.JobWaiter{
		JobWaiterTarget:     seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: target, WaiterID: "waiter"}},
		JobForegroundIntent: seam.JobForegroundIntent{Parent: parent}, State: seam.JobWaiterTerminal, TransferCommandID: "detach", TransferReceiptID: "detach-receipt",
	}, Delivery: &seam.JobResultOutboxRecord{ResultID: resultIdentity(result), Result: result, State: seam.JobResultEnrolled}}
}

// ResultOwed (what the storage sweep archives by) and DeleteResultToPreserve (what the delete fence reads) are one rule:
// a job the sweep calls settled is never one the fence refuses as unverified, and one that is owed is never passed silently.
func TestResultOwedAndTheDeleteFenceAreOneRule(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := newStore(files, jobfiles.New(files, nil), nil)
	cases := []owedCase{
		{"no waiter, no delivery", func(b *body) { b.Waiter, b.Delivery = nil, nil }, false, false},
		{"the caller received the result in line", func(b *body) { b.Waiter.TransferCommandID, b.Delivery = "", nil }, false, false},
		{"its waiter is still attached", func(b *body) {
			b.Waiter.TransferCommandID, b.Waiter.State, b.Delivery = "", seam.JobWaiterAttached, nil
		}, true, false},
		{"handed to the parent, no delivery recorded", func(b *body) { b.Delivery = nil }, true, false},
		{"a delivery but no waiter", func(b *body) { b.Waiter = nil }, true, false},
		{"a delivery for a waiter never handed over", func(b *body) { b.Waiter.TransferCommandID = "" }, true, false},
		{"delivery pending", func(b *body) { b.Delivery.State = seam.JobResultPending }, true, true},
		{"delivery held", func(b *body) { b.Delivery.State = seam.JobResultHeld }, true, true},
		{"enrolled by this run", func(b *body) { b.DeliveryEpoch = s.deliveryEpoch }, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := owedFixture()
			tc.mutate(&b)
			raw, err := json.Marshal(b)
			if err != nil {
				t.Fatal(err)
			}
			job := jobfiles.Job{ID: "job", Kind: Kind, State: jobfiles.StateDone, Body: raw}
			owed, why, err := s.ResultOwed(context.Background(), job)
			if err != nil || owed != tc.owed || (owed && why == "") {
				t.Fatalf("owed=%v why=%q err=%v, want owed=%v", owed, why, err, tc.owed)
			}
			result, fenceErr := DeleteResultToPreserve(job)
			switch {
			case !tc.owed && !tc.preserve && (result != nil || fenceErr != nil):
				t.Fatalf("the sweep calls it settled but the fence has an objection: %v %v", result, fenceErr)
			case tc.owed && !tc.preserve && fenceErr == nil && result == nil:
				t.Fatalf("it is owed and the fence passed it silently")
			case tc.preserve && result == nil:
				t.Fatalf("a transferred result was not handed to the fence to protect: %v", fenceErr)
			}
		})
	}
}

// An earlier run's enrolled wake counts as delivered only when the parent's transcript shows it.
func TestAWakeEnrolledByAnEarlierRunIsOwedUntilTheParentShowsIt(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := newStore(files, jobfiles.New(files, nil), nil)
	b := owedFixture()
	b.DeliveryEpoch = "an-earlier-run"
	raw, _ := json.Marshal(b)
	job := jobfiles.Job{ID: "job", Kind: Kind, State: jobfiles.StateDone, Body: raw}
	ask := func() (bool, error) { owed, _, err := s.ResultOwed(context.Background(), job); return owed, err }
	if owed, err := ask(); err != nil || !owed {
		t.Fatalf("with no transcript check available it must be owed: %v %v", owed, err)
	}
	for _, tc := range []struct {
		name    string
		done    bool
		err     error
		owed    bool
		wantErr bool
	}{
		{"the parent shows it", true, nil, false, false},
		{"the parent does not show it", false, nil, true, false},
		{"the parent cannot be read", false, errors.New("disk said no"), false, true},
		{"the parent conversation is gone", false, seam.TypedError{Code: seam.CodeConversationMissing, Message: "gone"}, true, false},
	} {
		s.observerMu.Lock()
		s.committed = func(context.Context, seam.OpaqueID, string) (bool, error) { return tc.done, tc.err }
		s.observerMu.Unlock()
		owed, err := ask()
		if owed != tc.owed || (err != nil) != tc.wantErr {
			t.Errorf("%s: owed=%v err=%v", tc.name, owed, err)
		}
	}
}

// An archived job this process has found settled is not read again by the recovery pass.
func TestArchivedJobsThatNeedNoRecoveryAreReadOnce(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jf := jobfiles.New(files, nil)
	s := newStore(files, jf, nil)
	b := owedFixture()
	b.Waiter, b.Delivery = nil, nil
	raw, _ := json.Marshal(b)
	if err := jf.Write(jobfiles.Job{ID: "job", Kind: Kind, State: jobfiles.StateDone, Body: raw}); err != nil {
		t.Fatal(err)
	}
	if err := jf.Archive("job"); err != nil {
		t.Fatal(err)
	}
	first, err := s.archivedDeliveryBodies(context.Background(), map[seam.OpaqueID]bool{})
	if err != nil || len(first) != 0 {
		t.Fatalf("a settled archived job was returned for recovery: %v %v", first, err)
	}
	s.archived.mu.Lock()
	_, known := s.archived.ids["job"]
	s.archived.mu.Unlock()
	if !known {
		t.Fatal("the settled archived job was not remembered, so every pass would read it again")
	}
	// One that could owe a delivery is returned every time.
	owing := owedFixture()
	owing.Delivery.State = seam.JobResultPending
	owing.Record.JobID = "owing"
	owing.Waiter.JobTarget.JobID, owing.Delivery.Result.Source.JobID = "owing", "owing"
	raw, _ = json.Marshal(owing)
	if err := jf.Write(jobfiles.Job{ID: "owing", Kind: Kind, State: jobfiles.StateDone, Body: raw}); err != nil {
		t.Fatal(err)
	}
	if err := jf.Archive("owing"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		got, err := s.archivedDeliveryBodies(context.Background(), map[seam.OpaqueID]bool{})
		if err != nil || len(got) != 1 || got[0].Record.JobID != "owing" {
			t.Fatalf("pass %d returned %v %v, want the one that may owe", i, got, err)
		}
	}
}
