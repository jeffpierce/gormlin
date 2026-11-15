package jobs

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDeleteGuardRequiresExactTransferredResult(t *testing.T) {
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	parent := seam.JobParent{Conversation: seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"}}
	result := seam.JobTerminalResult{SchemaVersion: seam.JobTerminalResultSchema, Source: target, SourceReceiptID: "receipt", WaiterID: "waiter", Parent: parent, Outcome: seam.JobSucceeded}
	b := body{Record: seam.JobRecord{JobTarget: target, ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobSucceeded}, Waiter: &seam.JobWaiter{
		JobWaiterTarget:     seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: target, WaiterID: "waiter"}},
		JobForegroundIntent: seam.JobForegroundIntent{Parent: parent}, State: seam.JobWaiterTerminal,
		TransferCommandID: "detach", TransferReceiptID: "detach-receipt",
	}, Delivery: &seam.JobResultOutboxRecord{ResultID: resultIdentity(result), Result: result}}
	job := func() jobfiles.Job {
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatal(err)
		}
		return jobfiles.Job{ID: "job", Kind: Kind, State: jobfiles.StateDone, Body: raw}
	}
	if err := VerifyDeleteResult(context.Background(), job(), nil); err == nil {
		t.Fatal("unavailable parent verifier was treated as preservation")
	}
	got, err := DeleteResultToPreserve(job())
	if err != nil || got == nil || got.ResultID != resultIdentity(result) || got.Result.Source != target {
		t.Fatalf("wrong result extracted: %+v %v", got, err)
	}
	if err := VerifyDeleteResult(context.Background(), job(), func(context.Context, seam.JobResultOutboxRecord) error {
		t.Fatal("unprotected verifier called")
		return nil
	}); err == nil {
		t.Fatal("an unprotected transcript observation was accepted")
	}
	b.Delivery.Result.Source.JobAttemptID = "other"
	if err := VerifyDeleteResult(context.Background(), job(), func(context.Context, seam.JobResultOutboxRecord) error {
		t.Fatal("verifier called for conflicting source")
		return nil
	}); err == nil {
		t.Fatal("a different job attempt was accepted")
	}
	b.Waiter.TransferCommandID = ""
	if err := VerifyDeleteResult(context.Background(), job(), nil); err == nil {
		t.Fatal("unverified attached foreground result was accepted")
	}
}
