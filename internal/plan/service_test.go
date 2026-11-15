package plan

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type memFacts map[string][]json.RawMessage

func (m memFacts) Append(_ context.Context, c, name string, v any) error {
	raw, _ := json.Marshal(v)
	m[c+"/"+name] = append(m[c+"/"+name], raw)
	return nil
}

func (m memFacts) Read(_ context.Context, c, name string, limit int) ([]json.RawMessage, bool, error) {
	all := m[c+"/"+name]
	if len(all) > limit {
		return all[len(all)-limit:], true, nil
	}
	return all, false, nil
}

type tierRecorder struct {
	tier *string
	rev  uint64
}

func (t *tierRecorder) SetConversationTier(_ context.Context, _ string, tier *string, rev uint64) error {
	t.tier, t.rev = tier, rev
	return nil
}

func TestProposeSupersedeDecide(t *testing.T) {
	ctx, facts := context.Background(), memFacts{}
	s := New(facts, nil)
	if err := s.Propose(ctx, "c", "t1", "obj", "first", []seam.GoalStep{{Text: "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.Propose(ctx, "c", "t2", "obj", "second", []seam.GoalStep{{Text: "a"}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordReturnTier(ctx, "c", "project"); err != nil {
		t.Fatal(err)
	}
	st, _ := s.Read(ctx, "c")
	if len(st.Plans) != 2 || st.Plans[0].State != StateSuperseded || st.Plans[1].State != StateProposed || st.ReturnTier != "project" {
		t.Fatalf("unexpected state %+v", st)
	}
	rev := uint64(7)
	tiers := &tierRecorder{}
	out, err := s.Decide(ctx, DecideInput{ConversationID: "c", ToolCallID: "t2", Decision: DecisionApprove, EditedPlan: "second, edited", ConfigRevision: &rev}, tiers, &goalRecorder{})
	if err != nil {
		t.Fatal(err)
	}
	if tiers.tier == nil || *tiers.tier != "project" || tiers.rev != 7 || !strings.Contains(out.Message, "second, edited") {
		t.Fatalf("tier %v rev %d message %q", tiers.tier, tiers.rev, out.Message)
	}
	if _, err := s.Decide(ctx, DecideInput{ConversationID: "c", ToolCallID: "t2", Decision: DecisionReject, Reason: "no"}, nil, nil); err == nil {
		t.Fatal("a decided plan must not be decided again")
	}
	st, _ = s.Read(ctx, "c")
	if st.Plans[1].State != StateApproved || st.Plans[1].EditedPlan != "second, edited" || st.ReturnTier != "project" {
		t.Fatalf("unexpected state after approve %+v", st)
	}
}

type goalRecorder struct {
	got []GoalFromPlan
}

func (g *goalRecorder) CreateGoal(_ context.Context, in GoalFromPlan) (GoalCreated, error) {
	g.got = append(g.got, in)
	return GoalCreated{GoalID: "goal-1", Replaced: []seam.ReplacedGoal{{GoalID: "goal-0", Objective: "older"}}}, nil
}

func TestApproveCreatesOneGoalFromEditedSteps(t *testing.T) {
	ctx, facts := context.Background(), memFacts{}
	s := New(facts, nil)
	steps := []seam.GoalStep{{Text: "one"}, {Text: "two"}}
	if err := s.Propose(ctx, "c", "t1", "Ship it", "the plan", steps); err != nil {
		t.Fatal(err)
	}
	goals := &goalRecorder{}
	edited := []seam.GoalStep{{Text: "one"}, {Text: "two, edited"}, {Text: "three"}}
	out, err := s.Decide(ctx, DecideInput{ConversationID: "c", ToolCallID: "t1", Decision: DecisionApprove, EditedSteps: edited}, nil, goals)
	if err != nil {
		t.Fatal(err)
	}
	if len(goals.got) != 1 || len(goals.got[0].Steps) != 3 || goals.got[0].Objective != "Ship it" || out.Record.GoalID != "goal-1" ||
		!strings.Contains(out.Message, "goal-1") || !strings.Contains(out.Message, "goal-0") || !strings.Contains(out.Message, "two, edited") {
		t.Fatalf("goal %+v record %+v message %q", goals.got, out.Record, out.Message)
	}
	if _, err := s.Decide(ctx, DecideInput{ConversationID: "c", ToolCallID: "t1", Decision: DecisionApprove}, nil, goals); err != nil || len(goals.got) != 1 {
		t.Fatal("re-delivering a decided plan must not create a second goal")
	}
}

func TestRejectCreatesNoGoal(t *testing.T) {
	ctx := context.Background()
	s := New(memFacts{}, nil)
	if err := s.Propose(ctx, "c", "t1", "obj", "plan", []seam.GoalStep{{Text: "a"}}); err != nil {
		t.Fatal(err)
	}
	goals := &goalRecorder{}
	if _, err := s.Decide(ctx, DecideInput{ConversationID: "c", ToolCallID: "t1", Decision: DecisionReject, Reason: "no"}, nil, goals); err != nil || len(goals.got) != 0 {
		t.Fatalf("err %v goals %v", err, goals.got)
	}
}

func TestStepBounds(t *testing.T) {
	long := strings.Repeat("x", seam.MaxGoalStepChars+1)
	if _, err := ValidSteps([]seam.GoalStep{{Text: long}}, false); err == nil || !strings.Contains(err.Error(), "200") {
		t.Fatalf("want the 200 character bound named, got %v", err)
	}
	if _, err := ValidSteps(make([]seam.GoalStep, seam.MaxGoalSteps+1), false); err == nil || !strings.Contains(err.Error(), "50") {
		t.Fatalf("want the 50 step bound named, got %v", err)
	}
}
