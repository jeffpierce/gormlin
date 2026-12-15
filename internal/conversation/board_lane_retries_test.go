package conversation

import (
	"cmp"
	"context"
	"slices"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestBoardLaneActivityAcrossRetries(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	lane := []seam.ConversationCoordinate{from, to}
	// 86 tasks with three retained conversations apiece.
	for i := len(lane); i < 86*3; i++ {
		c, err := createRootWithTitleSource(ctx, "agent", "Retry", "manual")
		if err != nil {
			t.Fatal(err)
		}
		lane = append(lane, c)
	}
	read := func() BoardLaneActivity {
		t.Helper()
		got, err := s.ReadBoardLaneActivity(ctx, lane)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	initial := read()
	if !initial.Allowed || initial.Reason != "settled" {
		t.Fatal(initial)
	}
	slices.Reverse(lane)
	lane = append(lane, lane...)
	if got := read(); got != initial {
		t.Fatal("order or duplicates changed dismissal")
	}
	slices.SortFunc(lane, func(a, b seam.ConversationCoordinate) int {
		return cmp.Compare(a.ConversationID, b.ConversationID)
	})
	op := string(seam.NewOpaqueID())
	last := lane[len(lane)-1]
	if err := admitDispatchIntent(dispatchIntent{OperationID: op, ConversationID: string(last.ConversationID), Active: true}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		journal.mu.Lock()
		delete(journal.intents, op)
		journal.mu.Unlock()
	})
	active := read()
	if active.Allowed || active.Reason != "work_unsettled" || active.ActivityToken == initial.ActivityToken {
		t.Fatal("last conversation did not prevent dismissal")
	}
	updateDispatchIntent(op, func(in *dispatchIntent) { in.Active, in.State = false, "completed" })
	if got := read(); !got.Allowed || got.ActivityToken == initial.ActivityToken || got.ActivityToken == active.ActivityToken {
		t.Fatal("settled work lost its activity change")
	}
}
