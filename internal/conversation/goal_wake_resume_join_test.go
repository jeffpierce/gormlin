package conversation

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type resumeTestTarget struct{}

func (resumeTestTarget) ResolveGoalTarget(_ context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: original, SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}, nil
}

func TestResumeWakeBindingFencesNewerPause(t *testing.T) {
	ctx, root := context.Background(), t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	c := NewStore(h, nil)
	if err := c.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coordinate, err := createRootWithTitleSource(ctx, "resume-agent", "Goal", "manual")
	if err != nil {
		t.Fatal(err)
	}
	g := goals.NewStore(h, resumeTestTarget{}, nil)
	caller := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
	spec := seam.GoalSpec{Objective: "finish", Steps: []seam.GoalStep{{Text: "work", Status: seam.GoalStepPending}}, Target: seam.GoalTarget{StandingAgentID: coordinate.StandingAgentID, Original: coordinate}}
	created, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, caller)
	if err != nil {
		t.Fatal(err)
	}
	d, err := g.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: created.GoalID, BoundaryOperationID: "op"})
	if err != nil || d.ContinuationCommand == "" {
		t.Fatalf("goal decision: %+v %v", d, err)
	}
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: "producer", PrincipalID: "p", StandingAgentID: coordinate.StandingAgentID, ConversationID: coordinate.ConversationID}
	producer, err := c.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	cmd := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: string(created.GoalID), CommandID: d.ContinuationCommand, ProducerRevision: 1, Source: coordinate, Destination: coordinate, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"), Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	interrupted := errors.New("simulated crash before binding")
	prepared, err := c.AdmitWake(ctx, producer, cmd, func(context.Context, seam.WakeAdmission) error { return interrupted })
	if !errors.Is(err, interrupted) {
		t.Fatalf("prepare: %v", err)
	}
	if _, found := c.ReadInboxItem(prepared.WorkOriginID); found {
		t.Fatal("prepared item was published")
	}
	paused, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause, GoalID: created.GoalID, GoalRevision: created.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	resume, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume", Action: seam.GoalResume, GoalID: created.GoalID, GoalRevision: paused.Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	g = goals.NewStore(h, resumeTestTarget{}, nil)
	target := d.Target
	observed, err := c.InspectGoalWakeRecovery(ctx, target, created.GoalID, d.ContinuationCommand, "")
	if err != nil || observed.State != "safe" || observed.Wake.WorkOriginID != prepared.WorkOriginID {
		t.Fatalf("inspect: %+v %v", observed, err)
	}
	_, err = c.RestoreGoalWake(ctx, target, created.GoalID, d.ContinuationCommand, "", func(bindCtx context.Context, wake seam.WakeAdmission) error {
		_, e := g.ApplyGoal(bindCtx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "new-pause", Action: seam.GoalPause, GoalID: created.GoalID, GoalRevision: resume.Revision}, caller)
		if e != nil {
			return e
		}
		return g.RestoreResumeBinding(bindCtx, "p", resume, d.DecisionID, wake.WorkOriginID, wake.CommandID)
	})
	if err == nil {
		t.Fatal("newer Pause did not fence restore")
	}
	if _, found := c.ReadInboxItem(prepared.WorkOriginID); found {
		t.Fatal("stale restore published the wake")
	}
	page, err := g.ReadGoal(ctx, seam.GoalReadQuery{GoalID: created.GoalID, PrincipalID: "p", Limit: 1})
	if err != nil || len(page.Goals) != 1 {
		t.Fatalf("read paused goal: %+v %v", page, err)
	}
	resume2, err := g.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "resume2", Action: seam.GoalResume, GoalID: created.GoalID, GoalRevision: page.Goals[0].Revision}, caller)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := c.RestoreGoalWake(ctx, target, created.GoalID, d.ContinuationCommand, "", func(bindCtx context.Context, wake seam.WakeAdmission) error {
		return g.RestoreResumeBinding(bindCtx, "p", resume2, d.DecisionID, wake.WorkOriginID, wake.CommandID)
	})
	if err != nil || restored.WorkOriginID != prepared.WorkOriginID {
		t.Fatalf("restore: %+v %v", restored, err)
	}
	if item, found := c.ReadInboxItem(restored.WorkOriginID); !found || item.State != "pending" {
		t.Fatalf("restored inbox: %+v found=%v", item, found)
	}
	if binding, found, err := g.GoalForContinuationInboxItem(ctx, restored.WorkOriginID); err != nil || !found || binding.DecisionID != d.DecisionID {
		t.Fatalf("restored binding: %+v found=%v err=%v", binding, found, err)
	}
}
