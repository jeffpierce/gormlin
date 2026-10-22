package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	reviewtool "github.com/jeffpierce/gormlin/internal/tools/review"
	"github.com/jeffpierce/gormlin/internal/usage"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func TestObserveReviewFeedbackUsesSharedInboxOperation(t *testing.T) {
	for _, active := range []bool{true, false} {
		name := "next_turn_gui"
		if active {
			name = "active_work_boundary"
		}
		t.Run(name, func(t *testing.T) { observeReviewFeedback(t, active) })
	}
}

func observeReviewFeedback(t *testing.T, active bool) {
	f := newChildRouteObserver(t)
	adapter := &feedbackInboxAdapter{}
	if active {
		adapter.boundary, adapter.release = make(chan struct{}), make(chan struct{})
	}
	f.adapter = adapter
	effort := "high"
	if _, err := f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "review-observer-activate", ExpectedRevision: 1,
		Source: "review observer", Patch: seam.ConfigPatch{General: &seam.GeneralPatch{ThinkingLevel: &effort}}}); err != nil {
		t.Fatal(err)
	}
	f.activate()
	current, err := f.config.Read(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	f.refresh()
	selected, _, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(int64(current.Revision)), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	workspacePath := filepath.Join(t.TempDir(), "review-workspace")
	if err := runLocalGit(workspacePath, "init", "-q"); err != nil {
		t.Fatal(err)
	}
	if err := runLocalGit(workspacePath, "config", "user.email", "observer@example.invalid"); err != nil {
		t.Fatal(err)
	}
	if err := runLocalGit(workspacePath, "config", "user.name", "Observer"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspacePath, "observed.txt"), []byte("controlled content\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := runLocalGit(workspacePath, "add", "observed.txt"); err != nil {
		t.Fatal(err)
	}
	if err := runLocalGit(workspacePath, "commit", "-qm", "controlled base"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(workspacePath, "observed.txt"), []byte("controlled content\nreview change\n"), 0600); err != nil {
		t.Fatal(err)
	}

	dags, err := dag.NewStore(dag.StoreConfig{Ledger: f.db, Conversations: f.store, Configuration: f.config, Lifetime: f.ctx})
	if err != nil {
		t.Fatal(err)
	}
	f.store.SetDAGWorkerTargetQualifier(dags.QualifyWorkerTargetTx)
	created, err := dags.CreateDAG(f.ctx, seam.DAGCreateCommand{AttachmentCoordinate: f.origin.AttachmentCoordinate, CommandID: "review-observer-create",
		ExpectedHeadID: f.parent.ConversationHeadID, ExpectedGeneration: f.parent.ExpectedConversationGeneration, ExpectedConfigRevision: current.Revision,
		ParentRouteModel: &selected, Definition: seam.DAGDefinition{Title: "Controlled review", Tasks: []seam.DAGTaskSpec{{
			Key: "review", Title: "Review", StandingAgentID: f.parent.StandingAgentID, RouteModel: &selected, Instructions: "publish controlled review"}}}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = dags.Advance(f.ctx, created.RunID, 1); err != nil {
		t.Fatal(err)
	}
	snapshot, err := dags.QueryDAG(f.ctx, seam.DAGQuery{Endpoint: f.origin.Endpoint, RunID: created.RunID})
	if err != nil || snapshot.Run == nil || len(snapshot.Run.Tasks) != 1 || len(snapshot.Run.Tasks[0].Attempts) != 1 {
		t.Fatalf("DAG attempt was not retained: %+v %v", snapshot.Run, err)
	}
	attempt := snapshot.Run.Tasks[0].Attempts[0]

	store := review.NewStore(f.db, dags, f.store, nil)
	store.SetConversationStore(f.store)
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "controlled_boundary", InputSchema: []byte(`{"type":"object","properties":{},"additionalProperties":false}`)},
		func(context.Context, tools.ToolCall) (string, error) { return "boundary reached", nil })
	registry.RegisterRich(reviewtool.Definition(), reviewtool.Handler(store, workspace.Root{Path: workspacePath, Source: workspace.SourceOverride}, nil))
	terminal := make(chan seam.OpaqueID, 8)
	authority := message.New(message.Config{WorkspaceRoot: workspacePath, Runtime: f.runtime, Store: f.store, Journal: f.store, LiveControls: f.store,
		UsageStore: usage.NewStore(f.db, nil), ReadRouteModelChoice: routeModelChoiceReader(f.config, f.inventory), Classifier: childObserverClassifier{}, Tools: registry,
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, err := f.config.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, err
		}, OnTerminal: func(id seam.OpaqueID) { terminal <- id }})
	defer authority.Close()

	producer, _, err := dags.OpenWorkProducer(f.ctx, f.ctx, created.RunID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: attempt.WorkOriginID, ProducerRevision: 1,
		Target: attempt.Child, ExpectedConfigRevision: attempt.ConfigRevision})
	if err != nil {
		t.Fatal(err)
	}
	dispatch, err := f.store.NewWorkDispatch(producer, f.origin.Endpoint, plan)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = authority.SendWork(f.ctx, dispatch, childObserverSink{}); err != nil {
		t.Fatal(err)
	}
	if active {
		select {
		case <-adapter.boundary:
		case <-time.After(10 * time.Second):
			t.Fatal("DAG child never reached the active tool boundary")
		}
	} else {
		waitFeedbackTerminal(t, terminal)
	}
	var original seam.ReviewProposal
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		proposals, queryErr := store.Query(f.ctx, f.origin.Endpoint, seam.ReviewQuery{Action: "list", RunID: created.RunID})
		if queryErr == nil && len(proposals.Proposals) == 1 {
			original = proposals.Proposals[0]
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if original.ID == "" {
		t.Fatal("original proposal was not published before active child boundary")
	}
	feedback := review.NewFeedbackAuthority(store, f.store, f.config.Read, f.ctx)
	command := seam.ReviewCommand{CommandID: "review-observer-request-changes", ProposalID: original.ID, Revision: original.Revision,
		Digest: original.Digest, Action: "request_changes", Feedback: "Please revise the controlled file."}
	queued, err := feedback.RequestChanges(f.ctx, f.origin.Endpoint, command)
	if err != nil || queued.Feedback == nil {
		t.Fatalf("RequestChanges did not admit feedback during active child: %+v %v", queued, err)
	}
	adapter.mu.Lock()
	adapter.feedback = queued.Feedback.WorkOriginID
	adapter.mu.Unlock()
	if active {
		close(adapter.release)
	} else if err = authority.ResumePendingInbox(f.ctx, f.origin.Endpoint); err != nil {
		t.Fatal(err)
	}
	sharedOperation := waitFeedbackTerminal(t, terminal)
	if !active {
		if err = authority.ResumePendingInbox(f.ctx, f.origin.Endpoint); err != nil {
			t.Fatal(err)
		}
	}
	if sharedOperation == "" {
		t.Fatal("shared inbox operation did not complete")
	}
	producerFeedback, _, err := feedback.OpenProducer(f.ctx, f.ctx, queued.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	delivery, err := f.store.ReadInboxWake(f.ctx, producerFeedback, queued.Feedback.WorkOriginID)
	if err != nil || delivery.Item.State != "delivered" || delivery.Accepted == nil || delivery.Result == nil || delivery.Accepted.OperationID != sharedOperation || delivery.Result.OperationID != sharedOperation {
		t.Fatalf("feedback did not resolve through the shared accepted operation/result: %+v %v", delivery, err)
	}
	firstWork, err := f.store.ReadWorkInvocation(f.ctx, producer, attempt.WorkOriginID)
	if err != nil || (active && firstWork.Accepted.OperationID != sharedOperation) || firstWork.Result == nil || firstWork.Result.Outcome != seam.OutcomeCompleted {
		t.Fatalf("active DAG operation did not complete after same-operation feedback: %+v %v", firstWork, err)
	}
	tx, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	var originJSON string
	err = tx.QueryRow(f.ctx, `SELECT origin_json FROM dispatch_intents WHERE operation_id=?`, string(sharedOperation)).Scan(&originJSON)
	tx.Close()
	var dispatchOrigin struct {
		Origin *seam.AcceptedOrigin `json:"origin"`
	}
	if err != nil || json.Unmarshal([]byte(originJSON), &dispatchOrigin) != nil || dispatchOrigin.Origin == nil ||
		(active && (dispatchOrigin.Origin.Kind != "work" || dispatchOrigin.Origin.Work == nil)) ||
		(!active && (dispatchOrigin.Origin.Kind != "local-gui" || dispatchOrigin.Origin.Work != nil)) {
		t.Fatalf("feedback did not use the expected real delivery origin: active=%t origin=%+v err=%v", active, dispatchOrigin.Origin, err)
	}
	usageRows, err := usage.NewStore(f.db, nil).Summary(f.ctx, seam.UsageSummaryRequest{Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	dispatched := 0
	for _, attempt := range usageRows.Attempts {
		if attempt.DispatchedAt != nil {
			dispatched++
		}
	}
	if dispatched < 4 {
		t.Fatalf("controlled provider handoffs missing usage dispatch timestamps: dispatched=%d attempts=%d", dispatched, len(usageRows.Attempts))
	}
	updated, err := store.Query(f.ctx, f.origin.Endpoint, seam.ReviewQuery{Action: "list", RunID: created.RunID})
	if err != nil || len(updated.Proposals) != 2 || updated.Proposals[0].SupersedesProposalID != original.ID {
		t.Fatalf("followup proposal did not supersede source: %+v %v", updated.Proposals, err)
	}
	t.Logf("request_changes_during_active_child=%t request_changes=%s inbox_item=%s inbox_state=%s shared_operation=%s delivery_origin=%s accepted=true result=%s dispatched_usage_attempts=%d followup=%s supersedes=%s controlled_provider_requests=4 per_feedback_enrollments=0",
		active, queued.TaskID, queued.Feedback.WorkOriginID, delivery.Item.State, sharedOperation, dispatchOrigin.Origin.Kind, delivery.Result.Outcome, dispatched, updated.Proposals[0].ID, updated.Proposals[0].SupersedesProposalID)
}

func waitFeedbackTerminal(t *testing.T, terminal <-chan seam.OpaqueID) seam.OpaqueID {
	t.Helper()
	select {
	case id := <-terminal:
		return id
	case <-time.After(10 * time.Second):
		t.Fatal("controlled review operation did not terminate")
		return ""
	}
}

func runLocalGit(dir string, args ...string) error {
	if dir != "" {
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
	}
	command := exec.Command("git", args...)
	command.Dir = dir
	return command.Run()
}
