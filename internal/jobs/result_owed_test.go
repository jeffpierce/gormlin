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
	name   string
	mutate func(b *body)
	owed   bool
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

func enrolledWithPublication(b *body) {
	b.Delivery.State = seam.JobResultEnrolled
	b.Delivery.Publication = &seam.JobResultPublication{ResultID: b.Delivery.ResultID, ReceiptID: "publication"}
}

func settledResolution(b *body, state seam.JobResultDeliveryState) {
	b.Delivery.State = state
	b.Delivery.Resolution = &seam.JobResultResolution{Choice: seam.JobResultChoiceDismiss, State: seam.JobResultResolutionSettled}
}

// Manual archive classifies a retained foreground result.
func TestResultOwedClassifiesTheRetainedResult(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := newStore(files, jobfiles.New(files, nil), nil)
	cases := []owedCase{
		{"no waiter, no delivery", func(b *body) { b.Waiter, b.Delivery = nil, nil }, false},
		{"the caller received the result in line", func(b *body) { b.Waiter.TransferCommandID, b.Delivery = "", nil }, false},
		{"its waiter is still attached", func(b *body) {
			b.Waiter.TransferCommandID, b.Waiter.State, b.Delivery = "", seam.JobWaiterAttached, nil
		}, false},
		{"handed to the parent, no delivery recorded", func(b *body) { b.Delivery = nil }, true},
		{"a delivery but no waiter", func(b *body) { b.Waiter = nil }, true},
		{"a delivery for a waiter never handed over", func(b *body) { b.Waiter.TransferCommandID = "" }, true},
		{"delivery pending", func(b *body) { b.Delivery.State = seam.JobResultPending }, true},
		{"delivery held", func(b *body) { b.Delivery.State = seam.JobResultHeld }, true},
		{"held with a saved publication", func(b *body) {
			b.Delivery.State, b.Delivery.Publication = seam.JobResultHeld, &seam.JobResultPublication{ResultID: b.Delivery.ResultID, ReceiptID: "publication"}
		}, true},
		{"enrolled without its publication", func(b *body) { b.Delivery.State = seam.JobResultEnrolled }, true},
		{"enrolled with its saved publication", enrolledWithPublication, false},
		{"delivered with a settled resolution", func(b *body) { settledResolution(b, seam.JobResultDelivered) }, false},
		{"dismissed with a settled resolution", func(b *body) { settledResolution(b, seam.JobResultDismissed) }, false},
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
		})
	}
}

func TestManualArchiveRefusal(t *testing.T) {
	r := newArchiveRig(t)
	b := owedFixture()
	job, err := jobFromBody(b)
	if err != nil {
		t.Fatal(err)
	}
	if err = r.s.RefuseArchive(job); !errors.Is(err, ErrResultOwed) {
		t.Fatalf("owed refusal: %v", err)
	}
}
