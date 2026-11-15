package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestCapturedResultReplayPreservesLaterJobState(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	origin := seam.OpaqueID("child-origin")
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result-one", ReceiptID: "result-receipt-one", ResultSequence: 1,
		ChildWorkOriginID: origin, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted,
		Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: "source-one", ReceiptID: "source-receipt-one"}, CreatedAt: time.Now().UTC()}
	rec := childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: identity, Child: child, Destination: parent}, Results: []seam.ChildResultObservation{obs}}
	if err := s.saveChildOrigin(rec); err != nil {
		t.Fatal(err)
	}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	command := seam.ChildResultCaptureCommand{CommandID: "capture-one", ProducerRevision: 1, ChildWorkOriginID: origin, Source: obs.Source}
	retained, err := s.CaptureChildResult(ctx, producer, command)
	var unresolved childCaptureSettlementError
	if !errors.As(err, &unresolved) || retained.ResultID != obs.ResultID {
		t.Fatalf("conflicting legacy state did not retain a retryable result: %+v %v", retained, err)
	}
	classified, classifyErr := s.ClassifyRestartCandidate(ctx, ChildRestartCandidate{Origin: origin, ResultID: obs.ResultID})
	if !errors.As(classifyErr, &unresolved) || classified.Case == RestartRepublish || classified.Case == RestartDelivered {
		t.Fatalf("explicit unsettled result was classified for delivery: %+v %v", classified, classifyErr)
	}
	job, _, err := h.Jobs.ReadRetained(string(origin))
	if err != nil || job.State != jobfiles.StateRunning {
		t.Fatalf("unproven legacy state was overwritten: %s %v", job.State, err)
	}
	job.State = jobfiles.StateDone
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	retained, err = s.CaptureChildResult(ctx, producer, command)
	if err != nil || retained.ResultID != obs.ResultID {
		t.Fatalf("matching state did not replay exact result: %+v %v", retained, err)
	}
	job, _, err = h.Jobs.ReadRetained(string(origin))
	if err != nil || json.Unmarshal(job.Body, &rec) != nil {
		t.Fatalf("read child body: %v", err)
	}
	newer := obs
	newer.ResultID, newer.ReceiptID, newer.ResultSequence = "result-two", "result-receipt-two", 2
	newer.Source = seam.ChildResultSource{Kind: childSourceConversation, OperationID: "source-two", ReceiptID: "source-receipt-two"}
	newer.Outcome = seam.OutcomeFailed
	rec.Results = append(rec.Results, newer)
	job.Body, err = json.Marshal(rec)
	if err != nil {
		t.Fatal(err)
	}
	job.State, job.Cause = jobfiles.StateCancelled, "stopped before provider admission"
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	retained, err = s.CaptureChildResult(ctx, producer, command)
	if err != nil || retained.ResultID != obs.ResultID {
		t.Fatalf("historical result did not replay: %+v %v", retained, err)
	}
	newCommand := seam.ChildResultCaptureCommand{CommandID: "capture-two", ProducerRevision: 1, ChildWorkOriginID: origin, Source: newer.Source}
	retained, err = s.CaptureChildResult(ctx, producer, newCommand)
	if !errors.As(err, &unresolved) || retained.ResultID != newer.ResultID {
		t.Fatalf("latest conflicting result did not stay unresolved: %+v %v", retained, err)
	}
	job, _, err = h.Jobs.ReadRetained(string(origin))
	if err != nil || job.State != jobfiles.StateCancelled || job.Cause != "stopped before provider admission" {
		t.Fatalf("result replay overwrote later Stop: %s %q %v", job.State, job.Cause, err)
	}
	newest := newer
	newest.ResultID, newest.ReceiptID, newest.ResultSequence = "result-three", "result-receipt-three", 3
	newest.Source = seam.ChildResultSource{Kind: childSourceConversation, OperationID: "source-three", ReceiptID: "source-receipt-three"}
	newestCommand := seam.ChildResultCaptureCommand{CommandID: "capture-three", ProducerRevision: 1, ChildWorkOriginID: origin, Source: newest.Source}
	pendingRoot, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	hold, err := beginPendingCaptureHold(h.Jobs, origin)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.closeIfDetached()
	known, lease, err := s.captureResultInJob(ctx, pendingRoot, identity, newestCommand, newest, hold)
	if err != nil || known {
		t.Fatalf("new result did not retain conflicting later state for review: known=%v err=%v", known, err)
	}
	// Simulate losing the write acknowledgment after the exact replacement.
	// The public retry must verify the original pinned replacement before projection.
	lease.release()
	job, _, err = h.Jobs.ReadRetained(string(origin))
	if err != nil || json.Unmarshal(job.Body, &rec) != nil || len(rec.Results) != 3 || job.State != jobfiles.StateCancelled || job.Cause != "stopped before provider admission" {
		t.Fatalf("new result or later Stop was lost: %+v %s %q %v", rec.Results, job.State, job.Cause, err)
	}
	retained, err = s.CaptureChildResult(ctx, producer, newestCommand)
	if !errors.As(err, &unresolved) || retained.ResultID != newest.ResultID {
		t.Fatalf("verified result did not retain its identity on retry: %+v %v", retained, err)
	}
	reopenedHomes, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	reopened := NewStore(reopenedHomes, nil)
	coldProducer, err := reopened.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = reopened.CaptureChildResult(ctx, coldProducer, newestCommand); !errors.As(err, &unresolved) {
		t.Fatalf("cold replay hid unresolved later state: %v", err)
	}
	cold, _, err := reopenedHomes.Jobs.ReadRetained(string(origin))
	if err != nil || cold.State != jobfiles.StateCancelled || cold.Cause != "stopped before provider admission" {
		t.Fatalf("cold replay overwrote later Stop: %s %q %v", cold.State, cold.Cause, err)
	}
	// A retained preimage after an uncertain attempt cannot prove that no
	// write occurred. The exact pending result must remain unavailable.
	unknown := newest
	unknown.ResultID, unknown.ReceiptID, unknown.ResultSequence = "result-four", "result-receipt-four", 4
	unknown.Source = seam.ChildResultSource{Kind: childSourceConversation, OperationID: "source-four", ReceiptID: "source-receipt-four"}
	unknownCommand := seam.ChildResultCaptureCommand{CommandID: "capture-four", ProducerRevision: 1, ChildWorkOriginID: origin, Source: unknown.Source}
	var saved childOriginRecord
	if err = json.Unmarshal(cold.Body, &saved); err != nil {
		t.Fatal(err)
	}
	saved.Results = append(saved.Results, unknown)
	attempted := cold
	attempted.Body, err = json.Marshal(saved)
	if err != nil {
		t.Fatal(err)
	}
	attempted = jobfiles.PrepareActiveReplacement(attempted)
	lease, err = reservePendingChildCapture(pendingRoot, identity, unknownCommand, unknown, cold, attempted, false)
	if err != nil {
		t.Fatal(err)
	}
	lease.release()
	if _, classifyErr = s.ClassifyRestartCandidate(ctx, ChildRestartCandidate{Origin: origin}); classifyErr == nil {
		t.Fatal("pending result was classified as absent during restart")
	}
	if err = s.validateRetainedParentChild(origin, parent); err == nil {
		t.Fatal("pending assignment was accepted for child creation")
	}
	if err = s.validateChildStopAssignment(producer, origin); err == nil {
		t.Fatal("pending assignment was accepted for Stop")
	}
	if got, retryErr := s.CaptureChildResult(ctx, producer, unknownCommand); retryErr == nil || got.ResultID != "" {
		t.Fatalf("unchanged preimage cleared uncertain result: %+v %v", got, retryErr)
	}
	lease, found, err := claimPendingChildCapture(ctx, pendingRoot, identity, unknownCommand)
	if err != nil || !found {
		t.Fatalf("uncertain attempt was not retained: found=%v err=%v", found, err)
	}
	// The fixture knows no write was attempted; production cannot infer that
	// from seeing the preimage after an uncertain write.
	lease.finishNoEffect()
}
