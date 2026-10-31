package plan

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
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
	if err := s.Propose(ctx, "c", "t1", "first"); err != nil {
		t.Fatal(err)
	}
	if err := s.Propose(ctx, "c", "t2", "second"); err != nil {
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
	out, err := s.Decide(ctx, DecideInput{ConversationID: "c", ToolCallID: "t2", Decision: DecisionApprove, EditedPlan: "second, edited", ConfigRevision: &rev}, tiers)
	if err != nil {
		t.Fatal(err)
	}
	if tiers.tier == nil || *tiers.tier != "project" || tiers.rev != 7 || !strings.Contains(out.Message, "second, edited") {
		t.Fatalf("tier %v rev %d message %q", tiers.tier, tiers.rev, out.Message)
	}
	if _, err := s.Decide(ctx, DecideInput{ConversationID: "c", ToolCallID: "t2", Decision: DecisionReject, Reason: "no"}, nil); err == nil {
		t.Fatal("a decided plan must not be decided again")
	}
	st, _ = s.Read(ctx, "c")
	if st.Plans[1].State != StateApproved || st.Plans[1].EditedPlan != "second, edited" || st.ReturnTier != "" {
		t.Fatalf("unexpected state after approve %+v", st)
	}
}

func TestTodoBounds(t *testing.T) {
	s := New(memFacts{}, nil)
	long := strings.Repeat("x", MaxTodoItemChars+1)
	if err := s.SetTodo(context.Background(), "c", "test", []TodoItem{{Text: long, Status: StatusPending}}); err == nil || !strings.Contains(err.Error(), "200") {
		t.Fatalf("want the 200 character bound named, got %v", err)
	}
	if err := s.SetTodo(context.Background(), "c", "test", make([]TodoItem, MaxTodoItems+1)); err == nil || !strings.Contains(err.Error(), "50") {
		t.Fatalf("want the 50 item bound named, got %v", err)
	}
}
