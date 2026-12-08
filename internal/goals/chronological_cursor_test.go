package goals

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The persisted cursor crosses the same-second .1/.11 boundary in the real
// goal reader, history catalog, and completion accounting recovery reader.
func TestGoalPagesContinueInChronologicalOrder(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil, nil)
	op := seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var ids []seam.OpaqueID
	for i, nanos := range []int{100000000, 110000000, 110000000} {
		id := fmt.Sprint(i)
		coord := seam.ConversationCoordinate{ConversationID: seam.OpaqueID("c" + id), StandingAgentID: "a", HeadID: "h"}
		spec := seam.GoalSpec{Objective: "test", Target: seam.GoalTarget{StandingAgentID: "a", Original: coord}}
		created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID("create" + id), Action: seam.GoalCreate, Spec: &spec}, op)
		if err != nil {
			t.Fatal(err)
		}
		_, err = s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID("complete" + id), Action: seam.GoalComplete, GoalID: created.GoalID, GoalRevision: created.Revision, Completion: &seam.GoalCompletion{Summary: "done"}}, op)
		if err != nil {
			t.Fatal(err)
		}
		g, err := s.load(created.GoalID)
		if err != nil {
			t.Fatal(err)
		}
		g.job.CreatedAt = base.Add(time.Duration(nanos))
		if err = s.save(g); err != nil {
			t.Fatal(err)
		}
		ids = append(ids, created.GoalID)
	}
	if ids[1] > ids[2] {
		ids[1], ids[2] = ids[2], ids[1]
	}
	for _, kind := range []string{"goals", "history", "accounting"} {
		t.Run(kind, func(t *testing.T) {
			cursor := ""
			for i, want := range ids {
				var got seam.OpaqueID
				var next string
				if kind == "accounting" {
					page, err := s.CompletedAccountingRecoveryPage(ctx, cursor, 1)
					if err != nil || len(page.Goals) != 1 {
						t.Fatalf("page %d: %+v, %v", i, page, err)
					}
					got, next = page.Goals[0].GoalID, page.NextCursor
				} else {
					q := seam.GoalReadQuery{PrincipalID: "p", StandingAgentID: "a", Limit: 1, Cursor: cursor}
					if kind == "history" {
						q.History = &seam.GoalHistoryReadQuery{}
					}
					page, err := s.ReadGoal(ctx, q)
					if err != nil {
						t.Fatal(err)
					}
					if kind == "history" {
						if len(page.History.Catalog) != 1 {
							t.Fatalf("page %d: %+v", i, page)
						}
						got = page.History.Catalog[0].GoalID
					} else {
						if len(page.Goals) != 1 {
							t.Fatalf("page %d: %+v", i, page)
						}
						got = page.Goals[0].GoalID
					}
					next = page.NextCursor
				}
				if got != want || (i < len(ids)-1) != (next != "") {
					t.Fatalf("page %d: got %s next=%t; want %s", i, got, next != "", want)
				}
				cursor = next
			}
		})
	}
	if _, err := s.CompletedAccountingRecoveryPage(ctx, encodeCursor("not-a-time", "id"), 1); err == nil {
		t.Fatal("malformed timestamp cursor accepted")
	}
}

func TestContinuationRecoveryUsesChronologicalBoundaries(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil, nil)
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	coord := seam.ConversationCoordinate{ConversationID: "c", StandingAgentID: "a", HeadID: "h"}
	spec := seam.GoalSpec{Objective: "test", Target: seam.GoalTarget{StandingAgentID: "a", Original: coord}}
	created, err := s.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec}, seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	g, err := s.load(created.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	g.body.Decisions = []seam.GoalContinuationDecision{
		{DecisionID: "first", Outcome: seam.GoalBoundaryContinueReady, ContinuationCommand: "cmd1", BootEpoch: s.epoch, RecordedAt: base.Add(100 * time.Millisecond)},
		{DecisionID: "second", Outcome: seam.GoalBoundaryContinueReady, ContinuationCommand: "cmd2", BootEpoch: s.epoch, RecordedAt: base.Add(110 * time.Millisecond)},
	}
	if err := s.save(g); err != nil {
		t.Fatal(err)
	}
	first, err := s.ListUnboundContinuationRecovery(ctx, "p", "a", "", 1)
	if err != nil || len(first.Candidates) != 1 || first.Candidates[0].Decision.DecisionID != "first" || first.Candidates[0].CauseCode != "later_goal_boundary" || first.NextCursor == "" {
		t.Fatalf("first page: %+v, %v", first, err)
	}
	second, err := s.ListUnboundContinuationRecovery(ctx, "p", "a", first.NextCursor, 1)
	if err != nil || len(second.Candidates) != 1 || second.Candidates[0].Decision.DecisionID != "second" || second.Candidates[0].Disposition != "eligible" || second.NextCursor != "" {
		t.Fatalf("second page: %+v, %v", second, err)
	}
}
