package goalruntime

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type goalTagRunStub struct{ err error }

func (s goalTagRunStub) TagRunToGoal(context.Context, seam.GoalRunTag) (seam.GoalRunTagResult, error) {
	return seam.GoalRunTagResult{Found: true, Added: true}, s.err
}

func TestGoalTagUnconfirmedReportsUnknownAndRetainsCause(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := New(goals.NewStore(h, originalTarget{}, nil), nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "tag fixture", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := r.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	secret := "authorization: Bearer synthetic-secret"
	original := errors.New(secret)
	unknown := seam.TypedError{Code: seam.CodeDAGHeld, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "run_write_unconfirmed"}}
	r.tag.runs = goalTagRunStub{err: errors.Join(unknown, original)}
	tag := seam.GoalJobTag{GoalID: created.GoalID, JobID: "run", PrincipalID: "p1", StandingAgentID: "a1", OperationID: "op"}
	receipt, err := r.TagGoalJob(ctx, tag)
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeGoalTagUnconfirmed || !errors.Is(err, original) || strings.Contains(err.Error(), "synthetic-secret") || receipt.Outcome != "" {
		t.Fatalf("unconfirmed tag = %+v, %#v", receipt, err)
	}
	if got := logs.String(); !strings.Contains(got, "may or may not have changed") || strings.Contains(got, "the job was not added") || strings.Contains(got, "synthetic-secret") || !strings.Contains(got, "<redacted>") {
		t.Fatalf("unconfirmed diagnostic = %s", got)
	}
	logs.Reset()
	r.tag.runs = goalTagRunStub{err: tagRefusal("definite refusal")}
	_, err = r.TagGoalJob(ctx, tag)
	if err == nil || !strings.Contains(logs.String(), "the job was not added") {
		t.Fatalf("definite refusal = %v, %s", err, logs.String())
	}
}
