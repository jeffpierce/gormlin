package goalruntime

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// goalTagRunStub answers each TagRunToGoal call from a script; the last answer repeats.
type goalTagRunStub struct {
	answers []goalTagRunAnswer
	calls   int
}

type goalTagRunAnswer struct {
	added bool
	err   error
}

func (s *goalTagRunStub) TagRunToGoal(context.Context, seam.GoalRunTag) (seam.GoalRunTagResult, error) {
	a := s.answers[min(s.calls, len(s.answers)-1)]
	s.calls++
	return seam.GoalRunTagResult{Found: true, Added: a.added}, a.err
}

func unconfirmedRunWrite(cause string) error {
	return errors.Join(seam.TypedError{Code: seam.CodeDAGHeld, UnderlyingCause: seam.UnderlyingCause{Source: "internal/dag", Type: "run_write_unconfirmed"}}, errors.New(cause))
}

func goalTagFixture(t *testing.T) (*Runtime, seam.GoalJobTag, *bytes.Buffer) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := New(goals.NewStore(h, originalTarget{}, nil), nil)
	coord := seam.ConversationCoordinate{ConversationID: "c1", StandingAgentID: "a1", HeadID: "h1"}
	spec := seam.GoalSpec{Objective: "tag fixture", Target: seam.GoalTarget{StandingAgentID: "a1", Original: coord}}
	created, err := r.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p1", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return r, seam.GoalJobTag{GoalID: created.GoalID, JobID: "run", PrincipalID: "p1", StandingAgentID: "a1", OperationID: "op"}, &logs
}

// A repeat tag of the same run is a success that says it was already tagged.
func TestGoalTagTwiceIsSuccessAlreadyTagged(t *testing.T) {
	r, tag, _ := goalTagFixture(t)
	r.tag.runs = &goalTagRunStub{answers: []goalTagRunAnswer{{added: true}, {added: false}}}
	first, err := r.TagGoalJob(context.Background(), tag)
	if err != nil || first.Outcome != "tagged" {
		t.Fatalf("first tag = %+v, %v", first, err)
	}
	second, err := r.TagGoalJob(context.Background(), tag)
	if err != nil || second.Outcome != "already_tagged" {
		t.Fatalf("repeat tag = %+v, %v", second, err)
	}
}

// A run write that could not be confirmed is written again at once; the tag is
// idempotent, so the second write either lands or finds the first one.
func TestGoalTagRetriesUnconfirmedRunWrite(t *testing.T) {
	r, tag, logs := goalTagFixture(t)
	stub := &goalTagRunStub{answers: []goalTagRunAnswer{{err: unconfirmedRunWrite("disk full")}, {added: true}}}
	r.tag.runs = stub
	receipt, err := r.TagGoalJob(context.Background(), tag)
	if err != nil || receipt.Outcome != "tagged" || stub.calls != 2 {
		t.Fatalf("tag after an unconfirmed run write = %+v, %v, calls %d", receipt, err, stub.calls)
	}
	if got := logs.String(); !strings.Contains(got, "goal job tag retried after an unconfirmed run write") {
		t.Fatalf("retry was not logged: %s", got)
	}
}

// When the write keeps failing the caller gets the cause in plain words, and
// the next tag is not refused: it is simply tried.
func TestGoalTagAfterFailedRunWriteSucceeds(t *testing.T) {
	r, tag, logs := goalTagFixture(t)
	stub := &goalTagRunStub{answers: []goalTagRunAnswer{{err: unconfirmedRunWrite("disk full")}, {err: unconfirmedRunWrite("disk full")}, {added: true}}}
	r.tag.runs = stub
	_, err := r.TagGoalJob(context.Background(), tag)
	var typed seam.TypedError
	if err == nil || errors.As(err, &typed) || !strings.Contains(err.Error(), "tag it again") {
		t.Fatalf("failed run write = %v", err)
	}
	if got := logs.String(); !strings.Contains(got, "goal job tag failed") || !strings.Contains(got, "disk full") || strings.Contains(got, "verify") {
		t.Fatalf("failure log = %s", got)
	}
	receipt, err := r.TagGoalJob(context.Background(), tag)
	if err != nil || receipt.Outcome != "tagged" {
		t.Fatalf("tag after a failed run write = %+v, %v", receipt, err)
	}
}
