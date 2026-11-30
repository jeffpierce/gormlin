package goalruntime

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestChildWakeRecoveryRestoresExactPreparedIdentity(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := conversation.NewStore(h, nil)
	if err = c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	createdConversation, err := c.NewConversation(ctx, seam.NewConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "new"}, Title: "Goal"})
	if err != nil {
		t.Fatal(err)
	}
	coord := createdConversation.Conversation
	g := goals.NewStore(h, originalTarget{}, nil)
	spec := seam.GoalSpec{Objective: "wait", Target: seam.GoalTarget{StandingAgentID: coord.StandingAgentID, Original: coord}}
	created, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = g.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: "parent", PrincipalID: "p", StandingAgentID: coord.StandingAgentID, ConversationID: coord.ConversationID, WorkRole: "primary"}); err != nil {
		t.Fatal(err)
	}
	job := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	body, err := json.Marshal(struct {
		Record seam.JobRecord `json:"record"`
	}{Record: seam.JobRecord{JobTarget: job}})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: "job", Kind: "command", State: jobfiles.StateRunning, Body: body}); err != nil {
		t.Fatal(err)
	}
	if _, found, err := g.LinkGoalChildJobToParentOperation(ctx, "parent", job); err != nil || !found {
		t.Fatalf("link: %v %v", found, err)
	}
	d, err := g.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "parent", OutstandingChildWork: []seam.OpaqueID{job.JobID}})
	if err != nil || d.Outcome != seam.GoalBoundaryAwaitChildren {
		t.Fatalf("await: %+v %v", d, err)
	}
	if _, found, err := g.RecordGoalChildJobOutcome(ctx, job, "completed", time.Now()); err != nil || !found {
		t.Fatalf("settle: %v %v", found, err)
	}
	if err = g.StartChildJobWake(ctx, created.GoalID, job); err != nil {
		t.Fatal(err)
	}
	d, err = g.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryCommandID: job.JobID})
	if err != nil || d.ContinuationCommand == "" {
		t.Fatalf("decision: %+v %v", d, err)
	}
	identity := seam.WorkProducerIdentity{Kind: conversation.GoalCommandWorkProducerKind, ResourceID: "producer", PrincipalID: "p", StandingAgentID: coord.StandingAgentID, ConversationID: coord.ConversationID}
	producer, err := c.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: string(created.GoalID), CommandID: d.ContinuationCommand, ProducerRevision: 1, Source: coord, Destination: coord, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"), Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	interrupted := errors.New("interrupted before binding")
	prepared, err := c.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error { return interrupted })
	if !errors.Is(err, interrupted) {
		t.Fatalf("prepare: %v", err)
	}
	if _, found := c.ReadInboxItem(prepared.WorkOriginID); found {
		t.Fatal("prepared wake became runnable")
	}
	g = goals.NewStore(h, originalTarget{}, nil)
	candidates, err := g.PendingChildJobWakes(ctx)
	if err != nil || len(candidates) != 1 {
		t.Fatalf("candidate: %+v %v", candidates, err)
	}
	r := New(g, nil)
	if err = r.recoverChildJobWake(ctx, ctx, c, candidates[0], nil); err != nil {
		t.Fatalf("recover: %v", err)
	}
	if item, found := c.ReadInboxItem(prepared.WorkOriginID); !found || item.State != "pending" {
		t.Fatalf("restored item: %+v %v", item, found)
	}
	if binding, found, err := g.GoalForContinuationInboxItem(ctx, prepared.WorkOriginID); err != nil || !found || binding.DecisionID != d.DecisionID {
		t.Fatalf("binding: %+v %v %v", binding, found, err)
	}
	if err = r.recoverChildJobWake(ctx, ctx, c, candidates[0], nil); err != nil {
		t.Fatalf("repeat: %v", err)
	}
	if pending, err := g.PendingChildJobWakes(ctx); err != nil || len(pending) != 1 || pending[0].Phase != "finished" {
		t.Fatalf("pending: %+v %v", pending, err)
	}
}

func TestChildWakeDecisionRequiresExactPrincipal(t *testing.T) {
	c := goals.ChildJobWakeCandidate{GoalID: "goal", PrincipalID: "principal", Job: seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}, GoalRevision: 4}
	d := seam.GoalContinuationDecision{GoalID: "goal", GoalRevision: 4, BoundaryCommandID: "job", Target: seam.GoalTarget{PrincipalID: "principal"}}
	if !exactChildWakeDecision(c, d) {
		t.Fatal("exact principal refused")
	}
	d.Target.PrincipalID = "other"
	if exactChildWakeDecision(c, d) {
		t.Fatal("different principal accepted")
	}
}
