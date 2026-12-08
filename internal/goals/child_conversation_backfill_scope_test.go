package goals

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func backfillScopeFixture(t *testing.T) (*Store, *homes.Homes, seam.OpaqueID, seam.OpaqueID) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, originalTarget{}, nil)
	coord := seam.ConversationCoordinate{ConversationID: "prime-main", StandingAgentID: "agent", HeadID: "head"}
	spec := seam.GoalSpec{Objective: "child", Target: seam.GoalTarget{StandingAgentID: "agent", Original: coord}}
	receipt, err := s.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "create", Action: seam.GoalCreate, Spec: &spec},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "principal", DirectHumanRequest: true})
	if err != nil {
		t.Fatal(err)
	}
	origin := seam.OpaqueID("legacy-child")
	g, err := s.load(receipt.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	g.body.Children = append(g.body.Children,
		childRecord{WorkOriginID: origin, GoalRevision: 1, State: "active"},
		childRecord{WorkOriginID: "known-child", GoalRevision: 1, State: "active", ConversationIDs: []seam.OpaqueID{"child-chat"}})
	if err = s.save(g); err != nil {
		t.Fatal(err)
	}
	if err = s.ensureAttributionIndex(); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(origin), Kind: "child", State: "done", Body: json.RawMessage(`{"admission":"{"}`)}); err != nil {
		t.Fatal(err)
	}
	return s, h, receipt.GoalID, origin
}

func TestChildConversationBackfillReadErrorDoesNotHoldUnrelatedConversation(t *testing.T) {
	s, _, _, _ := backfillScopeFixture(t)
	_, _, held, err := s.HoldGoalChildConversation(context.Background(), "prime-main")
	if err != nil || held {
		t.Fatalf("unrelated conversation was held: held=%v err=%v", held, err)
	}
}

func TestChildConversationBackfillErrorHoldsFailingOriginAndRetryReleases(t *testing.T) {
	s, h, goalID, origin := backfillScopeFixture(t)
	conversation := seam.OpaqueID("child-chat")
	s.attr.mu.Lock()
	s.attr.conv[conversation] = addConvOwner(s.attr.conv[conversation], convOwner{goal: goalID, origin: origin})
	s.attr.unlinkedChildren[origin] = goalID
	s.attr.mu.Unlock()
	released := make(chan seam.GoalChildRelease, 1)
	s.OnGoalChildConversationsReleased(func(r seam.GoalChildRelease) { released <- r })
	_, _, held, err := s.HoldGoalChildConversation(context.Background(), conversation)
	var failure childBackfillFailure
	if !held || !errors.As(err, &failure) || failure.origin != origin {
		t.Fatalf("owner error was not typed and held: held=%v err=%T %v", held, err, err)
	}
	s.childHolds.mu.Lock()
	_, registered := s.childHolds.held[goalID][conversation]
	s.childHolds.mu.Unlock()
	if !registered {
		t.Fatal("failing origin conversation was not registered for release")
	}
	ad := seam.ChildAdmission{WorkOriginID: origin, Child: seam.ConversationCoordinate{ConversationID: conversation}}
	body, err := json.Marshal(map[string]any{"admission": ad})
	if err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(jobfiles.Job{ID: string(origin), Kind: "child", State: "done", Body: body}); err != nil {
		t.Fatal(err)
	}
	if err = s.recoverRetainedChildConversations(context.Background(), nil); err != nil {
		t.Fatalf("retry failed after assignment read recovered: %v", err)
	}
	select {
	case r := <-released:
		if len(r.Conversations) != 1 || r.Conversations[0] != conversation {
			t.Fatalf("released conversations = %v", r.Conversations)
		}
	case <-time.After(time.Second):
		t.Fatal("held conversation was not released after assignment recovery")
	}
}
