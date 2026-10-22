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

// This support check uses the real DAG/child admission APIs and only seeds the
// provider acceptance rows that the runtime normally writes after a send.
func TestWorkerHoldSQLRoundTrip(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	l, err := ledger.Open(ctx, filepath.Join(root, "hold.db"), nil)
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
	endpoint, err := conversations.OpenEndpoint(ctx, "hold-sql-test-host")
	if err != nil {
		t.Fatal(err)
	}
	defer conversations.CloseEndpoint(ctx, endpoint)
	opened, err := conversations.ResumeConversation(ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "hold-sql-open", Endpoint: endpoint}, ConversationID: route.Target.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(StoreConfig{Ledger: l, Conversations: conversations, Configuration: authority, Lifetime: ctx, WorkerWaiting: func(seam.OpaqueID, string) bool { return true }})
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := authority.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.CreateDAG(ctx, seam.DAGCreateCommand{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision, ConversationID: route.Target.ConversationID}, CommandID: "hold-sql-create", ExpectedHeadID: route.Target.HeadID, ExpectedGeneration: route.Target.Generation, ExpectedConfigRevision: cfg.Revision, ParentBindingID: bindingID, Definition: seam.DAGDefinition{Title: "hold SQL", Tasks: []seam.DAGTaskSpec{{Key: "one", Title: "One", StandingAgentID: route.Target.StandingAgentID, ModelBindingID: bindingID, Instructions: "hold"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.Advance(ctx, created.RunID, 1); err != nil {
		t.Fatal(err)
	}
	view, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: created.RunID})
	if err != nil {
		t.Fatal(err)
	}
	task := view.Run.Tasks[0]
	attempt := task.CurrentAttemptID
	tx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var origin, childJSON, originOp, principal, parentAgent, parentConv string
	if err = tx.QueryRow(ctx, `SELECT a.work_origin_id,a.child_json,w.operation_id,w.principal_id,w.standing_agent_id,w.producer_conversation_id FROM dag_attempts a JOIN work_origins w ON w.work_origin_id=a.work_origin_id WHERE a.attempt_id=?`, string(attempt)).Scan(&origin, &childJSON, &originOp, &principal, &parentAgent, &parentConv); err != nil {
		t.Fatal(err)
	}
	tx.Close()
	var admission seam.ChildAdmission
	if err = json.Unmarshal([]byte(childJSON), &admission); err != nil {
		t.Fatal(err)
	}
	providerOp, invocation := seam.NewOpaqueID(), seam.NewOpaqueID()
	commandID := seam.NewOpaqueID()
	acceptedAt := time.Now().UTC()
	cmd := seam.WorkDispatchCommand{CommandID: commandID, WorkOriginID: seam.OpaqueID(origin), ProducerRevision: 1, Target: admission.Child, ExpectedConfigRevision: cfg.Revision}
	accepted := seam.Accepted{Envelope: seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: providerOp, TraceID: seam.NewOpaqueID(), CreatedAt: acceptedAt, ConfigRevision: seam.ConfigRevisionInt(int64(cfg.Revision))}, CommandID: commandID, StandingAgentID: admission.Child.StandingAgentID, ConversationID: admission.Child.ConversationID, ConversationHeadID: admission.Child.HeadID, ExpectedConversationGeneration: admission.Child.Generation, MessageID: seam.NewOpaqueID(), MessageGeneration: seam.FirstMessageGeneration, State: seam.AcceptanceAccepted, ReceiptID: seam.NewOpaqueID(), Input: &seam.Content{}}
	originView := seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: admission.Child.ConversationID}, Work: &seam.AcceptedWorkOrigin{WorkOriginID: seam.OpaqueID(origin), OriginOperationID: seam.OpaqueID(originOp), InvocationID: invocation, Producer: seam.WorkProducerIdentity{Kind: producerKind, ResourceID: created.RunID, PrincipalID: seam.OpaqueID(principal), StandingAgentID: seam.OpaqueID(parentAgent), ConversationID: seam.OpaqueID(parentConv)}}}
	accepted.Causal.ParentOperationID = &originView.Work.OriginOperationID
	commandJSON, _ := json.Marshal(cmd)
	digestInput, _ := json.Marshal(struct {
		Action  string                   `json:"action"`
		Command seam.WorkDispatchCommand `json:"command"`
	}{"work-dispatch", cmd})
	commandDigest := sha256.Sum256(digestInput)
	acceptedJSON, _ := json.Marshal(accepted)
	originJSON, _ := json.Marshal(struct {
		Origin   *seam.AcceptedOrigin `json:"origin"`
		Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	}{&originView, endpoint})
	writeTx, err := l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = writeTx.Exec(ctx, `INSERT INTO dispatch_intents(operation_id,command_id,conversation_id,expected_head_id,expected_generation,command_json,accepted_json,origin_json,state,active,accepted_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`, string(providerOp), string(commandID), string(admission.Child.ConversationID), string(admission.Child.HeadID), admission.Child.Generation, string(commandJSON), string(acceptedJSON), string(originJSON), "accepted", 1, acceptedAt.Format(time.RFC3339Nano))
	if err == nil {
		_, err = writeTx.Exec(ctx, `INSERT INTO work_invocations(invocation_id,work_origin_id,command_id,request_digest,request_json,operation_id,created_at) VALUES(?,?,?,?,?,?,?)`, string(invocation), origin, string(commandID), hex.EncodeToString(commandDigest[:]), string(commandJSON), string(providerOp), acceptedAt.Format(time.RFC3339Nano))
	}
	if err == nil {
		_, err = writeTx.Exec(ctx, "UPDATE dag_attempts SET operation_id=? WHERE attempt_id=?", string(providerOp), string(attempt))
	}
	if err != nil {
		writeTx.Rollback()
		t.Fatal(err)
	}
	if err = writeTx.Commit(); err != nil {
		t.Fatal(err)
	}
	identity := seam.DAGWorkerIdentity{OperationID: providerOp, ToolCallID: "call-1", StandingAgentID: admission.Child.StandingAgentID, ConfigRevision: seam.ConfigRevisionInt(int64(cfg.Revision)), Origin: originView}
	goalSource, err := store.ReadDAGGoalSource(ctx, identity)
	if err != nil || goalSource.RunID != created.RunID || goalSource.TaskID != task.TaskID || goalSource.AttemptID != attempt || goalSource.WorkOriginID != seam.OpaqueID(origin) || goalSource.CallerOperationID != "" {
		t.Fatalf("GUI Jobs goal source = %+v, %v", goalSource, err)
	}
	snap, err := store.BeginHold(ctx, identity, seam.DAGHoldRequest{Question: "Need a decision", Evidence: "evidence", Proposal: &seam.DAGHoldProposal{Summary: "Use plan", Resolution: "Proceed"}})
	if err != nil {
		t.Fatal(err)
	}
	if snap.Proposal == nil || snap.State != holdOpen {
		t.Fatalf("begin snapshot = %+v", snap)
	}
	ruling, err := store.RuleHold(ctx, seam.DAGHoldRulingCommand{Endpoint: endpoint, CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), ExpectedRevision: view.Revision + 1, ExpectedConfigRevision: cfg.Revision, RunID: created.RunID, TaskID: task.TaskID, ExpectedAttemptID: attempt, HoldID: snap.HoldID, ExpectedHoldGeneration: snap.Generation, Action: "approve_proposal", ProposalID: snap.Proposal.ProposalID})
	if err != nil {
		t.Fatal(err)
	}
	if !ruling.Applied || ruling.Disposition != "ruling_recorded" {
		t.Fatalf("rule mutation = %+v", ruling)
	}
	reply, ok, err := store.ReceiveHoldRuling(ctx, identity, snap.HoldID, ruling.HoldGeneration)
	if err != nil || !ok || reply.Ruling.Reply != "Proceed" {
		t.Fatalf("receive = %+v ok=%v err=%v", reply, ok, err)
	}
	// Exercise the nullable no-proposal projection after the full ruling path.
	childRaw, _ := json.Marshal(admission.Child)
	secondHold := seam.NewOpaqueID()
	writeTx, err = l.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, err = writeTx.Exec(ctx, `INSERT INTO dag_holds(hold_id,sequence,run_id,task_id,attempt_id,work_origin_id,operation_id,tool_call_id,principal_id,standing_agent_id,config_revision,child_json,question,evidence,proposal_json,request_digest,state,generation,created_at,updated_at) VALUES(?,(SELECT COALESCE(MAX(sequence),0)+1 FROM dag_holds),?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, string(secondHold), string(created.RunID), string(task.TaskID), string(attempt), origin, string(providerOp), "call-2", principal, string(admission.Child.StandingAgentID), cfg.Revision, string(childRaw), "No proposal", "evidence", "", "second-digest", holdOpen, 1, acceptedAt.Format(time.RFC3339Nano), acceptedAt.Format(time.RFC3339Nano))
	if err != nil {
		writeTx.Rollback()
		t.Fatal(err)
	}
	if err = writeTx.Commit(); err != nil {
		t.Fatal(err)
	}
	projected, err := store.QueryDAG(ctx, seam.DAGQuery{Endpoint: endpoint, RunID: created.RunID})
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, h := range projected.Holds {
		if h.HoldID == secondHold {
			found = true
			if h.Proposal != nil || h.Ruling != nil {
				t.Fatalf("no-proposal projection fabricated metadata: %+v", h)
			}
		}
	}
	if !found {
		t.Fatalf("no-proposal hold missing from projection: %+v", projected.Holds)
	}
}
