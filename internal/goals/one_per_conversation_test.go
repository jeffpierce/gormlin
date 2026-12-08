package goals

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type successorTestResolver struct{ fail bool }

func (r successorTestResolver) ResolveGoalTarget(_ context.Context, principal, standing seam.OpaqueID, original seam.ConversationCoordinate) (seam.GoalTarget, error) {
	if r.fail {
		return seam.GoalTarget{}, errors.New("successor unavailable")
	}
	target := seam.GoalTarget{PrincipalID: principal, StandingAgentID: standing, Original: original, Current: original, ChainState: "current"}
	if original.ConversationID == "a" {
		successor := original
		successor.ConversationID = "b"
		target.Current = successor
		target.SuccessorLinks = []seam.GoalTargetSuccessor{{Predecessor: original, Successor: successor}}
	}
	return target, nil
}

func TestGoalGuardSuccessorAndSafeRefusal(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s := NewStore(h, successorTestResolver{}, slog.New(slog.NewTextHandler(&logs, nil)))
	coordinate := func(id seam.OpaqueID) seam.ConversationCoordinate {
		return seam.ConversationCoordinate{ConversationID: id, StandingAgentID: "agent", HeadID: "head"}
	}
	spec := func(id seam.OpaqueID) *seam.GoalSpec {
		return &seam.GoalSpec{Objective: "private objective sentinel", Target: seam.GoalTarget{StandingAgentID: "agent", Original: coordinate(id)}}
	}
	op := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal"}
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "principal", DirectHumanRequest: true, SourceHumanMessageID: "human"}
	create := func(id string, target seam.OpaqueID, actor seam.GoalCommandContext) error {
		_, e := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(id), Action: seam.GoalCreate, Spec: spec(target)}, actor)
		return e
	}
	if err := create("create", "a", op); err != nil {
		t.Fatal(err)
	}
	err = create("duplicate", "b", agent)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeGoalActiveExists || !strings.Contains(err.Error(), "private objective sentinel") {
		t.Fatalf("expected useful duplicate refusal, got %v", err)
	}
	if strings.Contains(logs.String(), "private objective sentinel") {
		t.Fatal("objective leaked to log")
	}
	otherPrincipal := agent
	otherPrincipal.PrincipalID = "other-principal"
	err = create("cross-principal", "b", otherPrincipal)
	if !errors.As(err, &typed) || typed.Code != seam.CodeGoalActiveExists {
		t.Fatalf("expected cross-principal duplicate refusal, got %v", err)
	}
	s.resolver = successorTestResolver{fail: true}
	if err := create("unresolved", "c", agent); err == nil || !strings.Contains(err.Error(), "successor unavailable") {
		t.Fatalf("expected unresolved target error, got %v", err)
	}
	if err := create("operator", "b", op); err != nil {
		t.Fatalf("operator exception: %v", err)
	}
}

func TestGoalChainsOverlapAcrossSuccessorCommit(t *testing.T) {
	a := seam.ConversationCoordinate{ConversationID: "a"}
	b := seam.ConversationCoordinate{ConversationID: "b"}
	c := seam.ConversationCoordinate{ConversationID: "c"}
	old := seam.GoalTarget{Original: b, Current: b}
	newer := seam.GoalTarget{Original: a, Current: c, SuccessorLinks: []seam.GoalTargetSuccessor{{Predecessor: a, Successor: b}, {Predecessor: b, Successor: c}}}
	if !goalChainsOverlap(old, newer) {
		t.Fatal("successor committed between observations hid common chain")
	}
}
