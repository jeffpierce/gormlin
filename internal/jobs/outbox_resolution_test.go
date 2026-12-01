package jobs

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type heldStatusReader struct{ status seam.JobResultParentStatus }

func (r *heldStatusReader) ReadJobResultParentStatus(context.Context, seam.JobParent) (seam.JobResultParentStatus, error) {
	return r.status, nil
}

type idempotentHeldInbox struct {
	calls        int
	wakes        int
	seen         map[seam.OpaqueID]seam.InboxItem
	loseFirstAck bool
}

func (i *idempotentHeldInbox) DeliverHeldJobResult(_ context.Context, _ seam.JobResultOutboxRecord, id seam.OpaqueID) (seam.InboxItem, error) {
	i.calls++
	if item, ok := i.seen[id]; ok {
		return item, nil
	}
	item := seam.InboxItem{ItemID: id, Origin: seam.InboxOriginWake}
	i.seen[id] = item
	i.wakes++
	if i.loseFirstAck {
		i.loseFirstAck = false
		return seam.InboxItem{}, seam.TypedError{Code: seam.CodeRouteUnavailable,
			UnderlyingCause: seam.UnderlyingCause{Source: "test", Type: "committed_ack_unknown"}}
	}
	return item, nil
}

type jobsTopicSink struct{ topics []seam.StateTopic }

func (s *jobsTopicSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	s.topics = append(s.topics, topic)
}

type heldFixture struct {
	store     *Store
	homes     *homes.Homes
	resultID  seam.OpaqueID
	reader    *heldStatusReader
	inbox     *idempotentHeldInbox
	logOutput *bytes.Buffer
}

func newHeldFixture(t *testing.T) heldFixture {
	t.Helper()
	var output bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&output, nil))
	h, err := homes.Open(t.TempDir(), logger)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, logger)
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	parent := seam.JobParent{
		OperationID: "parent-operation",
		Conversation: seam.ConversationCoordinate{ConversationID: "parent-conversation",
			StandingAgentID: "agent", HeadID: "head", Generation: 1},
	}
	now := time.Now().UTC()
	result := seam.JobTerminalResult{
		SchemaVersion: seam.JobTerminalResultSchema, Source: target, SourceReceiptID: "job-receipt",
		WaiterID: "waiter", Parent: parent, Outcome: seam.JobSucceeded, ObservedAt: now,
	}
	resultID := resultIdentity(result)
	delivery := seam.JobResultOutboxRecord{ResultID: resultID, Result: result, State: seam.JobResultHeld,
		ReasonCode: "job_result_delivery_unknown", CreatedAt: now, UpdatedAt: now}
	producer := seam.JobProducer{PrincipalID: "principal", HostID: "host", ConversationID: "parent-conversation",
		StandingAgentID: "agent", OperationID: "job-operation", ToolCallID: "job-call",
		ConfigRevision: seam.ConfigRevisionInt(1)}
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 2, CreationToken: "created"}
	record := seam.JobRecord{JobTarget: target, JobStartIntent: seam.JobStartIntent{Producer: producer, Owner: owner},
		ReceiptID: "job-receipt", State: seam.JobTerminal, Outcome: seam.JobSucceeded, CreatedAt: now, UpdatedAt: now}
	waiter := &seam.JobWaiter{JobWaiterTarget: seam.JobWaiterTarget{
		JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: target, WaiterID: "waiter"}},
		JobForegroundIntent: seam.JobForegroundIntent{Parent: parent}, State: seam.JobWaiterTerminal,
		TransferCommandID: "transfer"}
	if err := store.save(body{Record: record, Waiter: waiter, SourceQualified: true, Delivery: &delivery}); err != nil {
		t.Fatal(err)
	}
	reader := &heldStatusReader{status: seam.JobResultParentStatus{
		State: seam.JobResultParentActive, EvidenceSource: "test_parent_active"}}
	inbox := &idempotentHeldInbox{seen: make(map[seam.OpaqueID]seam.InboxItem)}
	store.SetJobResultResolutionDependencies(reader, inbox)
	return heldFixture{store: store, homes: h, resultID: resultID, reader: reader, inbox: inbox, logOutput: &output}
}

func resolveCommand(resultID seam.OpaqueID, choice seam.JobResultResolutionChoice) seam.HeldJobResultResolveCommand {
	return seam.HeldJobResultResolveCommand{ResultID: resultID, Choice: choice, Actor: "operator",
		PrincipalID: "principal", OwnerMachineID: "machine"}
}

func TestHeldResultDeliverIsIdempotentAndSettles(t *testing.T) {
	ctx := context.Background()
	f := newHeldFixture(t)
	f.inbox.loseFirstAck = true
	if _, err := f.store.ResolveHeldJobResult(ctx, resolveCommand(f.resultID, seam.JobResultChoiceDeliver)); err == nil {
		t.Fatal("lost inbox acknowledgement was reported as resolved")
	}
	prepared, err := f.store.resultByID(ctx, f.resultID)
	if err != nil || prepared.Delivery.Resolution == nil || prepared.Delivery.Resolution.InboxItemID == "" ||
		!prepared.Delivery.Resolution.DuplicateAccepted {
		t.Fatalf("prepared stable receipt=%+v err=%v", prepared.Delivery, err)
	}
	firstID := prepared.Delivery.Resolution.InboxItemID
	reply, err := f.store.ResolveHeldJobResult(ctx, resolveCommand(f.resultID, seam.JobResultChoiceDeliver))
	if err != nil || reply.Disposition != "resolved" || !reply.DuplicateAccepted || reply.InboxItemID != firstID {
		t.Fatalf("deliver reply=%+v err=%v", reply, err)
	}
	if f.inbox.calls != 2 || f.inbox.wakes != 1 {
		t.Fatalf("delivery calls=%d wakes=%d; want a stable inbox retry and one wake", f.inbox.calls, f.inbox.wakes)
	}
	again, err := f.store.ResolveHeldJobResult(ctx, resolveCommand(f.resultID, seam.JobResultChoiceDeliver))
	if err != nil || again.Disposition != "already_resolved" || f.inbox.calls != 2 {
		t.Fatalf("idempotent resolve=%+v err=%v calls=%d", again, err, f.inbox.calls)
	}
	row, err := f.store.resultByID(ctx, f.resultID)
	if err != nil || row.Delivery.State != seam.JobResultDelivered ||
		row.Delivery.Resolution.State != seam.JobResultResolutionSettled {
		t.Fatalf("delivery did not settle: %+v err=%v", row.Delivery, err)
	}
}

func TestHeldResultDismissSettlesAndScopeIsEnforced(t *testing.T) {
	f := newHeldFixture(t)
	command := resolveCommand(f.resultID, seam.JobResultChoiceDismiss)
	command.PrincipalID = "another-principal"
	if _, err := f.store.ResolveHeldJobResult(context.Background(), command); err == nil {
		t.Fatal("foreign principal resolved a held result")
	} else {
		var coded interface{ JobErrorCode() seam.Code }
		if !errors.As(err, &coded) || coded.JobErrorCode() != seam.CodeJobDenied {
			t.Fatalf("foreign principal refusal=%v", err)
		}
	}
	command.PrincipalID = "principal"
	reply, err := f.store.ResolveHeldJobResult(context.Background(), command)
	if err != nil || reply.Disposition != "resolved" || reply.Choice != seam.JobResultChoiceDismiss {
		t.Fatalf("dismiss reply=%+v err=%v", reply, err)
	}
	row, err := f.store.resultByID(context.Background(), f.resultID)
	if err != nil || row.Delivery.State != seam.JobResultDismissed ||
		row.Delivery.Resolution.Cause != "operator_dismissed" {
		t.Fatalf("dismiss did not settle: %+v err=%v", row.Delivery, err)
	}
}

func TestHeldResultDeliverRefusesEndedOrMissingParent(t *testing.T) {
	for _, tc := range []struct {
		state seam.JobResultParentState
		cause string
	}{
		{seam.JobResultParentEnded, "parent_work_ended"},
		{seam.JobResultParentConversationGone, "parent_conversation_gone"},
	} {
		t.Run(tc.cause, func(t *testing.T) {
			f := newHeldFixture(t)
			f.reader.status = seam.JobResultParentStatus{State: tc.state, EvidenceSource: "test_parent_end"}
			_, err := f.store.ResolveHeldJobResult(context.Background(), resolveCommand(f.resultID, seam.JobResultChoiceDeliver))
			var typed seam.TypedError
			if !errors.As(err, &typed) || typed.UnderlyingCause.Type != tc.cause {
				t.Fatalf("refusal=%v, want typed cause %q", err, tc.cause)
			}
			row, readErr := f.store.resultByID(context.Background(), f.resultID)
			if readErr != nil || row.Delivery.State != seam.JobResultDismissed ||
				row.Delivery.Resolution.Cause != "parent_ended" || f.inbox.calls != 0 {
				t.Fatalf("ended parent was not auto-dismissed: %+v err=%v inbox=%d", row.Delivery, readErr, f.inbox.calls)
			}
		})
	}
}

func TestFinishedParentHoldAutoDismissesWithInfoAndJobsSignal(t *testing.T) {
	f := newHeldFixture(t)
	f.reader.status = seam.JobResultParentStatus{State: seam.JobResultParentEnded,
		EvidenceSource: "dag_attempt_or_run_terminal", RunID: "run", TaskID: "task", AttemptID: "attempt"}
	sink := &jobsTopicSink{}
	f.homes.Jobs.SetStateChangeSink(sink)
	settled, err := f.store.SettleEndedHeldJobResults(context.Background())
	if err != nil || settled != 1 {
		t.Fatalf("settled=%d err=%v", settled, err)
	}
	row, err := f.store.resultByID(context.Background(), f.resultID)
	if err != nil || row.Delivery.State != seam.JobResultDismissed || row.Delivery.Resolution.Cause != "parent_ended" {
		t.Fatalf("held parent result=%+v err=%v", row.Delivery, err)
	}
	output := f.logOutput.String()
	if !bytes.Contains([]byte(output), []byte("job result auto-dismissed because parent work ended")) ||
		!bytes.Contains([]byte(output), []byte(`"level":"INFO"`)) ||
		bytes.Contains([]byte(output), []byte(`"level":"WARN"`)) {
		t.Fatalf("automatic settlement log should be INFO with no WARN: %s", output)
	}
	foundJobs := false
	for _, topic := range sink.topics {
		foundJobs = foundJobs || topic == seam.StateTopicJobs
	}
	if !foundJobs {
		t.Fatalf("job settlement emitted no Jobs change signal: %v", sink.topics)
	}
}
