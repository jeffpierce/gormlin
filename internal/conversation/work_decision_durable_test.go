package conversation

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type failDecisionAppend struct{ context.Context }

func (c failDecisionAppend) Err() error {
	pcs := make([]uintptr, 16)
	frames := runtime.CallersFrames(pcs[:runtime.Callers(2, pcs)])
	for {
		frame, more := frames.Next()
		if strings.HasSuffix(frame.Function, "(*TranscriptFiles).appendWorkDecision") {
			return errors.New("synthetic decision append failure")
		}
		if !more {
			break
		}
	}
	return c.Context.Err()
}

func TestWorkDecisionRetainsExactReceiptAcrossFailureAndColdReplay(t *testing.T) {
	s, producer, dispatch, send, accepted := workStopFixture(t)
	accepted.State = seam.AcceptanceRejected
	accepted.Error = &seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "synthetic refusal"}
	_, _, err := dispatch.RecordWorkDecision(failDecisionAppend{context.Background()}, send, accepted, seam.OutcomeFailed)
	if err == nil {
		t.Fatal("injected append failure was hidden")
	}
	work.mu.Lock()
	pending := work.pendingDecisions[dispatch.command.CommandID]
	if pending == nil {
		work.mu.Unlock()
		t.Fatal("possible decision write lost its owner")
	}
	decisionID, receiptID := pending.decision.DecisionID, pending.decision.ReceiptID
	work.mu.Unlock()
	_, replay, err := dispatch.Prepare(context.Background())
	if err != nil || replay == nil || replay.OperationID != accepted.OperationID {
		t.Fatalf("exact decision reconciliation failed: %+v %v", replay, err)
	}
	work.mu.Lock()
	saved := work.decisions[workDecisionKey{dispatch.command.WorkOriginID, dispatch.command.CommandID}]
	delete(work.decisions, workDecisionKey{dispatch.command.WorkOriginID, dispatch.command.CommandID})
	delete(work.decided, dispatch.command.CommandID)
	delete(work.freshOrigins, dispatch.command.WorkOriginID)
	delete(work.plans, dispatch.command.WorkOriginID)
	delete(work.planCommands, dispatch.command.CommandID)
	work.mu.Unlock()
	if saved.DecisionID != decisionID || saved.ReceiptID != receiptID {
		t.Fatal("reconciliation minted a different decision identity")
	}
	reopened, err := s.NewWorkDispatch(producer, seam.SurfaceEndpoint{EndpointID: "new-endpoint"}, dispatch.command)
	if err != nil {
		t.Fatal(err)
	}
	_, replay, err = reopened.Prepare(context.Background())
	if err != nil || replay == nil || replay.OperationID != accepted.OperationID || replay.State != seam.AcceptanceRejected {
		t.Fatalf("cold decision replay failed: %+v %v", replay, err)
	}
	source := seam.ChildResultSource{Kind: childSourceAdmission, OperationID: accepted.OperationID, ReceiptID: receiptID, DecisionCommandID: dispatch.command.CommandID}
	observation, err := resolveChildOutcome(context.Background(), producer, dispatch.command.WorkOriginID, source)
	if err != nil || observation.DecisionID != decisionID || observation.Outcome != seam.OutcomeFailed {
		t.Fatalf("cold decision source failed: %+v %v", observation, err)
	}
	for _, mismatch := range []string{"receipt", "operation"} {
		changed := source
		if mismatch == "receipt" {
			changed.ReceiptID = seam.NewOpaqueID()
		} else {
			changed.OperationID = seam.NewOpaqueID()
		}
		if _, err = resolveChildOutcome(context.Background(), producer, dispatch.command.WorkOriginID, changed); err == nil {
			t.Fatalf("changed %s was accepted", mismatch)
		}
	}
	job, err := s.homes.Jobs.Read(string(dispatch.command.WorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	job.State = jobfiles.StateInterrupted
	job.Cause = "interrupted assignment remains authoritative"
	if err = s.homes.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	restart, err := s.ClassifyRestartCandidate(context.Background(), ChildRestartCandidate{Origin: dispatch.command.WorkOriginID})
	if err != nil || restart.Case != RestartDecision || restart.Source == nil || *restart.Source != source {
		t.Fatalf("restart did not select the original refusal: %+v %v", restart, err)
	}
	captured, err := s.CaptureChildResult(context.Background(), producer, seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: dispatch.command.WorkOriginID, Source: source})
	if err != nil || captured.DecisionID != decisionID || captured.Outcome != seam.OutcomeFailed {
		t.Fatalf("restart refusal was not saved as its own observation: %+v %v", captured, err)
	}
	job, err = s.homes.Jobs.Read(string(dispatch.command.WorkOriginID))
	if err != nil || job.State != jobfiles.StateInterrupted || job.Cause != "interrupted assignment remains authoritative" {
		t.Fatalf("historical refusal changed the child job: %+v %v", job, err)
	}
	restart, err = s.ClassifyRestartCandidate(context.Background(), ChildRestartCandidate{Origin: dispatch.command.WorkOriginID})
	if err != nil || restart.Case != RestartNoDelivery {
		t.Fatalf("retained historical refusal was misclassified: %+v %v", restart, err)
	}
}
