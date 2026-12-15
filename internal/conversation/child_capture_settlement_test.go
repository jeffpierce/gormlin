package conversation

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A replayed capture answers with the saved result and never rewrites a job
// state that later control (a Stop) already changed; the state is not a reason
// to refuse the result.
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
	if err != nil || retained.ResultID != obs.ResultID {
		t.Fatalf("a saved result with a job state of its own was refused: %+v %v", retained, err)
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
	if err != nil || retained.ResultID != newer.ResultID {
		t.Fatalf("latest result under a later Stop was refused: %+v %v", retained, err)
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
		t.Fatalf("new result did not keep the later job state: known=%v err=%v", known, err)
	}
	lease.finishDetached() // the capture finishes its lease once the result is in child state
	if checkPendingChildCaptureOrigin(pendingRoot, origin) != nil {
		t.Fatal("a finished capture left a pending entry")
	}
	job, _, err = h.Jobs.ReadRetained(string(origin))
	if err != nil || json.Unmarshal(job.Body, &rec) != nil || len(rec.Results) != 3 || job.State != jobfiles.StateCancelled || job.Cause != "stopped before provider admission" {
		t.Fatalf("new result or later Stop was lost: %+v %s %q %v", rec.Results, job.State, job.Cause, err)
	}
	retained, err = s.CaptureChildResult(ctx, producer, newestCommand)
	if err != nil || retained.ResultID != newest.ResultID {
		t.Fatalf("saved result did not replay on retry: %+v %v", retained, err)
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
	if got, err := reopened.CaptureChildResult(ctx, coldProducer, newestCommand); err != nil || got.ResultID != newest.ResultID {
		t.Fatalf("cold replay refused a saved result: %+v %v", got, err)
	}
	cold, _, err := reopenedHomes.Jobs.ReadRetained(string(origin))
	if err != nil || cold.State != jobfiles.StateCancelled || cold.Cause != "stopped before provider admission" {
		t.Fatalf("cold replay overwrote later Stop: %s %q %v", cold.State, cold.Cause, err)
	}
}

// A retained child record no longer re-proves itself before a capture. Rows
// without a result id or an ordering, rows sharing a sequence or a source, and
// rows whose saved identity differs from the observation are read past; the
// new result is captured and stored once. (Before: each of these refused the
// capture with "inconsistent identity or ordering", "differs from its captured
// identity" or "source already has another retained identity".)
func TestCaptureSettlementSkipsMalformedRowsInsteadOfRefusing(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	origin := seam.NewOpaqueID()
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: identity, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	row := func(id seam.OpaqueID, seq int64) seam.ChildResultObservation {
		return seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: id, ReceiptID: seam.OpaqueID("receipt-" + string(id)), ResultSequence: seq,
			ChildWorkOriginID: origin, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted,
			Source: seam.ChildResultSource{Kind: childSourceConversation, OperationID: seam.OpaqueID("op-" + string(id)), ReceiptID: seam.OpaqueID("source-" + string(id))}}
	}
	source := seam.ChildResultSource{Kind: childSourceConversation, OperationID: "op-new", ReceiptID: "source-new"}
	duplicateSource := row("source-a", 4)
	duplicateSource.Source = source
	noResultID := row("", 9)
	otherChild := row("other-child", 5)
	otherChild.Producer = seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "other", PrincipalID: "other", ConversationID: "other-parent", StandingAgentID: "other-agent"}
	otherChild.Parent = seam.ConversationCoordinate{ConversationID: "other-parent", StandingAgentID: "other-agent"}
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Results = append(rec.Results, row("sequence-a", 3), row("sequence-b", 3), duplicateSource, noResultID, otherChild)
	if job.Body, err = json.Marshal(rec); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}

	obs := row("new-result", 10)
	obs.Source = source // the same source as an already saved, different result
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	hold, err := beginPendingCaptureHold(h.Jobs, origin)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.closeIfDetached()
	command := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: source}
	childCloseoutMu.Lock()
	_, lease, err := s.captureResultInJob(ctx, root, identity, command, obs, hold)
	childCloseoutMu.Unlock()
	if err != nil || lease == nil {
		t.Fatalf("a capture over unreadable or duplicated rows was refused: %v", err)
	}
	lease.finishDetached()
	if err = checkPendingChildCaptureOrigin(root, origin); err != nil {
		t.Fatalf("a returned capture left a pending entry: %v", err)
	}
	stored, _, err := h.Jobs.ReadRetained(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(stored.Body, &rec); err != nil {
		t.Fatal(err)
	}
	rows := 0
	for _, r := range rec.Results {
		if r.ResultID == obs.ResultID {
			rows++
		}
	}
	if rows != 1 {
		t.Fatalf("the captured result is stored %d times, want once: %+v", rows, rec.Results)
	}
}

// A saved row with the same result id and different bytes no longer refuses
// the capture of that result: the saved copy is the answer, and no second row
// is written.
func TestCaptureSettlementTreatsASavedResultIDAsFound(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	origin := seam.NewOpaqueID()
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: identity, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	source := seam.ChildResultSource{Kind: childSourceConversation, OperationID: "op", ReceiptID: "source"}
	saved := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result", ReceiptID: "saved-receipt", ResultSequence: 1,
		ChildWorkOriginID: origin, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: source}
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil {
		t.Fatal(err)
	}
	rec.Results = append(rec.Results, saved)
	if job.Body, err = json.Marshal(rec); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}

	observed := saved
	observed.ReceiptID = "observed-receipt"
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	hold, err := beginPendingCaptureHold(h.Jobs, origin)
	if err != nil {
		t.Fatal(err)
	}
	defer hold.closeIfDetached()
	command := seam.ChildResultCaptureCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: origin, Source: source}
	childCloseoutMu.Lock()
	_, lease, err := s.captureResultInJob(ctx, root, identity, command, observed, hold)
	childCloseoutMu.Unlock()
	if err != nil || lease != nil {
		t.Fatalf("a saved result id with different bytes was refused or written again: err=%v lease=%v", err, lease)
	}
	stored, _, err := h.Jobs.ReadRetained(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	if err = json.Unmarshal(stored.Body, &rec); err != nil {
		t.Fatal(err)
	}
	if len(rec.Results) != 1 || rec.Results[0].ReceiptID != saved.ReceiptID {
		t.Fatalf("the saved copy was rewritten: %+v", rec.Results)
	}
}
