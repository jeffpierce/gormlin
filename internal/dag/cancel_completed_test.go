package dag

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Source85 completed the provider operation before Stop reached its evicted
// active-registry entry. The request's not_found must not strand the saved job.
func TestRunStopNotFoundReconcilesCompletedChild(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "stop-completed.db"), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	if _, _, err = l.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	state, bindingID := canaryProviderState(t)
	seed := config.Defaults().WithDataRoot(root)
	seed.Providers = &state
	authority, err := config.OpenAuthority(ctx, l, seed, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer authority.Close()
	conversations := conversation.NewStore(l, nil)
	route, err := conversations.EnsureStandingRoute(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := conversations.OpenEndpoint(ctx, "stop-completed-host")
	if err != nil {
		t.Fatal(err)
	}
	defer conversations.CloseEndpoint(ctx, endpoint)
	opened, err := conversations.ResumeConversation(ctx, seam.ResumeConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "stop-completed-open", Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(StoreConfig{Ledger: l, Conversations: conversations, Configuration: authority, Lifetime: ctx})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.CreateDAG(ctx, seam.DAGCreateCommand{
		AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision, ConversationID: route.Target.ConversationID},
		CommandID:            "stop-completed-create", ExpectedHeadID: route.Target.HeadID, ExpectedGeneration: route.Target.Generation, ExpectedConfigRevision: cfg.Revision, ParentBindingID: bindingID,
		Definition: seam.DAGDefinition{Title: "Completed before Stop", Tasks: []seam.DAGTaskSpec{{Key: "one", Title: "One", StandingAgentID: route.Target.StandingAgentID, ModelBindingID: bindingID, Instructions: "Return retained output"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if n, err := store.Advance(ctx, created.RunID, 1); err != nil || n != 1 {
		t.Fatalf("admission=%d err=%v", n, err)
	}
	view, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: created.RunID})
	if err != nil {
		t.Fatal(err)
	}
	task := view.Run.Tasks[0]
	attempt := task.Attempts[0]
	producer, _, err := store.OpenWorkProducer(ctx, ctx, created.RunID)
	if err != nil {
		t.Fatal(err)
	}
	source := retainCompletedChildForCancel(t, l, conversations, producer, endpoint, attempt, cfg.Revision)
	observation, err := conversations.CaptureChildResult(ctx, producer, seam.ChildResultCaptureCommand{
		CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ChildWorkOriginID: attempt.WorkOriginID, Source: source})
	if err != nil {
		t.Fatal(err)
	}
	// The child is already durably completed, but Jobs has not reconciled it.
	stopped, err := store.ControlDAG(ctx, seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "stop-completed-stop", Action: "stop_run", RunID: created.RunID, ExpectedRunRevision: view.Run.Revision})
	if err != nil || stopped.Disposition != "stop_requested" {
		t.Fatalf("Stop=%+v err=%v", stopped, err)
	}
	pending, err := store.PendingCancels(ctx, created.RunID)
	if err != nil || len(pending) != 1 {
		t.Fatalf("pending=%+v err=%v", pending, err)
	}
	for range 2 { // Replaying the same request observation is idempotent.
		if err = store.RecordCancelResponse(ctx, created.RunID, attempt.AttemptID, pending[0].CommandID, string(seam.CancelNotFound)); err != nil {
			t.Fatal(err)
		}
	}
	before, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: created.RunID})
	if err != nil {
		t.Fatal(err)
	}
	if before.Run.Tasks[0].State == "completed" || before.Run.Tasks[0].State == "cancelled" {
		t.Fatalf("request fabricated an outcome: %+v", before.Run.Tasks[0])
	}
	if err = store.Reconcile(ctx, created.RunID); err != nil {
		t.Fatal(err)
	}
	after, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: created.RunID})
	if err != nil {
		t.Fatal(err)
	}
	actual := after.Run.Tasks[0].Attempts[0]
	if after.Run.State != "completed" || !after.Run.StopRequested || after.Run.Tasks[0].State != "completed" || actual.State != "completed" {
		t.Fatalf("settlement=%+v", after.Run)
	}
	if actual.AttemptID != attempt.AttemptID || actual.OperationID != source.OperationID || !actual.CancelRequested || actual.CancelResponse != string(seam.CancelNotFound) {
		t.Fatalf("attempt identity/request changed: %+v", actual)
	}
	if len(actual.Results) != 1 || actual.Results[0].ResultID != observation.ResultID || actual.Results[0].Source != source || actual.Results[0].Outcome != seam.OutcomeCompleted {
		t.Fatalf("source changed: %+v", actual.Results)
	}
	if after.Run.Tasks[0].EffectiveResultID != observation.ResultID {
		t.Fatalf("effective query result=%q want=%q", after.Run.Tasks[0].EffectiveResultID, observation.ResultID)
	}
	if pending, err = store.PendingCancels(ctx, created.RunID); err != nil || len(pending) != 0 {
		t.Fatalf("unsettled request=%+v err=%v", pending, err)
	}
	if n, err := store.Advance(ctx, created.RunID, 1); err != nil || n != 0 {
		t.Fatalf("admitted after Stop: %d err=%v", n, err)
	}
	if _, err = store.ControlDAG(ctx, seam.DAGTaskCommand{Endpoint: endpoint, CommandID: "stop-completed-retry", Action: "retry", RunID: created.RunID, TaskID: task.TaskID, ExpectedAttemptID: attempt.AttemptID}); err == nil {
		t.Fatal("retry admitted after whole-run Stop")
	}
}

// Like the existing worker-hold fixture, seed only provider acceptance rows;
// completion and the qualified child observation use the normal authorities.
func retainCompletedChildForCancel(t *testing.T, l *ledger.Ledger, conversations *conversation.Store, producer *conversation.WorkProducer, endpoint seam.SurfaceEndpoint, attempt seam.DAGAttemptSnapshot, revision uint64) seam.ChildResultSource {
	t.Helper()
	ctx := context.Background()
	work := seam.WorkDispatchCommand{CommandID: seam.NewOpaqueID(), WorkOriginID: attempt.WorkOriginID, ProducerRevision: 1, Target: attempt.Child, ExpectedConfigRevision: revision}
	dispatch, err := conversations.NewWorkDispatch(producer, endpoint, work)
	if err != nil {
		t.Fatal(err)
	}
	cmd, _, err := dispatch.Prepare(ctx)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	operation := seam.NewOpaqueID()
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: operation, TraceID: seam.NewOpaqueID(), CreatedAt: now,
		Causal: seam.Causal{ParentOperationID: &cmd.Origin.Work.OriginOperationID}}, CommandID: cmd.CommandID, StandingAgentID: cmd.StandingAgentID, ConversationID: cmd.ConversationID,
		ConversationHeadID: cmd.ConversationHeadID, ExpectedConversationGeneration: cmd.ExpectedConversationGeneration, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration,
		State: seam.AcceptanceAccepted, ReceiptID: seam.NewOpaqueID(), Input: &cmd.Input}
	sendJSON, _ := json.Marshal(cmd)
	workJSON, _ := json.Marshal(work)
	acceptedJSON, _ := json.Marshal(accepted)
	originJSON, _ := json.Marshal(struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}{cmd.Origin, endpoint})
	digestJSON, _ := json.Marshal(struct {
		Action  string                   `json:"action"`
		Command seam.WorkDispatchCommand `json:"command"`
	}{"work-dispatch", work})
	sum := sha256.Sum256(digestJSON)
	tx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	_, err = tx.Exec(ctx, `INSERT INTO dispatch_intents(operation_id,command_id,conversation_id,expected_head_id,expected_generation,command_json,accepted_json,origin_json,state,active,accepted_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, operation, cmd.CommandID, cmd.ConversationID, cmd.ConversationHeadID, cmd.ExpectedConversationGeneration, string(sendJSON), string(acceptedJSON), string(originJSON), "accepted", 1, now.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(ctx, `INSERT INTO work_invocations(invocation_id,work_origin_id,command_id,request_digest,request_json,operation_id,created_at) VALUES(?,?,?,?,?,?,?)`, cmd.Origin.Work.InvocationID, attempt.WorkOriginID, cmd.CommandID, hex.EncodeToString(sum[:]), string(workJSON), operation, now.Format(time.RFC3339Nano))
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	response := seam.TextContent("Retained completed output")
	receipt := seam.Receipt{Envelope: seam.Envelope{SchemaVersion: seam.SchemaReceipt, OperationID: operation, CreatedAt: now}, ReceiptID: accepted.ReceiptID, CommandID: cmd.CommandID, Outcome: seam.OutcomeCompleted}
	result := seam.Result{Envelope: seam.Envelope{SchemaVersion: seam.SchemaResult, OperationID: operation, CreatedAt: now}, ConversationID: cmd.ConversationID, StandingAgentID: cmd.StandingAgentID, MessageID: cmd.MessageID, MessageGeneration: cmd.MessageGeneration, ReceiptID: accepted.ReceiptID, Outcome: seam.OutcomeCompleted, Response: &response}
	receiptJSON, _ := json.Marshal(receipt)
	resultJSON, _ := json.Marshal(result)
	inputJSON, _ := json.Marshal(cmd.Input)
	responseJSON, _ := json.Marshal(response)
	_, err = conversation.CommitCompleted(ctx, l, nil, conversation.CommitRequest{ConversationID: string(cmd.ConversationID), OperationID: string(operation), CommandID: string(cmd.CommandID), ExpectedGeneration: int64(cmd.ExpectedConversationGeneration), Receipt: receiptJSON, Result: resultJSON, ReceiptID: string(accepted.ReceiptID), ConfigRevision: revision,
		UserMessage: conversation.Message{MessageID: string(cmd.MessageID), Content: inputJSON}, AssistantMessage: conversation.Message{MessageID: string(seam.NewOpaqueID()), Content: responseJSON}})
	if err != nil {
		t.Fatal(err)
	}
	return seam.ChildResultSource{Kind: "provider_result", OperationID: operation, ReceiptID: accepted.ReceiptID}
}
