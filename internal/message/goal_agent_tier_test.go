package message

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type sameTarget struct{}

func (sameTarget) ResolveGoalTarget(_ context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	return seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: original,
		SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}, nil
}

// Project lead ruling 2026-11-22: an agent cannot give itself more access than
// it was allowed. A goal the agent set in Project mode stays at Project after
// the conversation is widened to Full, including after a restart (a fresh
// store reading the goal file); an operator-set goal follows the current mode.
func TestAgentSetGoalTurnsStayAtTheirCreationTier(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	quiet := slog.New(slog.NewTextHandler(io.Discard, nil))
	store := goals.NewStore(h, sameTarget{}, quiet)
	create := func(conversation seam.OpaqueID, caller seam.GoalCommandContext) {
		t.Helper()
		spec := seam.GoalSpec{Objective: "tidy the docs", Steps: []seam.GoalStep{{Text: "tidy", Status: seam.GoalStepInProgress}},
			Target: seam.GoalTarget{StandingAgentID: "a1", Original: seam.ConversationCoordinate{ConversationID: conversation, StandingAgentID: "a1", HeadID: "h1"}}}
		caller.PrincipalID, caller.SourceConversationID, caller.SourceOperationID, caller.DeferKickoff = "p1", conversation, "create-"+conversation, true
		if _, err := store.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "k-" + conversation, Action: seam.GoalCreate, Spec: &spec}, caller); err != nil {
			t.Fatalf("create in %s: %v", conversation, err)
		}
	}
	create("agent-conv", seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent,
		AgentAuthority: &seam.GoalAgentAuthority{StandingAgentID: "a1", Role: "prime", PermissionTier: seam.PermissionTierProject}})
	create("operator-conv", seam.GoalCommandContext{Actor: seam.GoalActorOperator})

	restarted := goals.NewStore(h, sameTarget{}, quiet)
	turnTier := func(conversation, operation seam.OpaqueID) seam.PermissionTier {
		t.Helper()
		reply, err := restarted.CaptureGoalExecution(ctx, seam.GoalExecutionCapture{OperationID: operation, PrincipalID: "p1",
			StandingAgentID: "a1", ConversationID: conversation, WorkRole: "primary"})
		if err != nil || !reply.Selected {
			t.Fatalf("continuation in %s: %v %+v", conversation, err, reply)
		}
		op := &opState{operationID: operation, permissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceConversation}}
		capAgentGoalTier(op, reply.Snapshot, quiet)
		return op.permissionTier.Tier
	}
	if got := turnTier("agent-conv", "op-agent"); got != seam.PermissionTierProject {
		t.Fatalf("agent-set goal continuation with the conversation at full: tier %q, want project", got)
	}
	if got := turnTier("operator-conv", "op-operator"); got != seam.PermissionTierFull {
		t.Fatalf("operator-set goal continuation with the conversation at full: tier %q, want full", got)
	}
}
