package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestLocalRolloverExactPendingWitness(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	id := seam.NewOpaqueID()
	start := seam.ContextRolloverStart{CommandID: id, ExpectedHeadID: from.HeadID, ExpectedGeneration: from.Generation}
	view := seam.ContextRollover{CommandID: id, Phase: "handoff_ready", Predecessor: from, Bootstrap: "handoff"}
	successor := seam.ConversationCoordinate{ConversationID: seam.NewOpaqueID(), StandingAgentID: from.StandingAgentID, HeadID: seam.NewOpaqueID(), Generation: 1}
	committed := view
	committed.Phase = "committed"
	committed.Successor = &successor
	committed.UpdatedAt = time.Now().UTC()
	fact := rolloverFact{View: committed, Start: start, Title: "continued"}
	files := s.transcriptFiles
	if err := files.AppendFact(ctx, string(successor.ConversationID), factRollover, fact); err != nil {
		t.Fatal(err)
	}
	unlockConv1 := files.lockConv(string(successor.ConversationID), "test")
	state, _, _, err := files.state(string(successor.ConversationID))
	if err != nil {
		unlockConv1()
		t.Fatal(err)
	}
	entry := state.ordered[len(state.ordered)-1].EntryID
	unlockConv1()
	hub.mu.Lock()
	hub.rollovers[id] = &rolloverRecord{view: view, start: start, pendingFact: &fact, pendingErr: &TranscriptAppendError{ConversationID: string(successor.ConversationID), EntryID: entry, MayHaveWritten: true, Err: errors.New("synthetic uncertain acknowledgement")}}
	hub.rolloverOrder = append(hub.rolloverOrder, id)
	hub.mu.Unlock()
	got, err := s.CommitContextRollover(ctx, id)
	if err != nil || got.Successor == nil || *got.Successor != successor {
		t.Fatalf("retry: %+v %v", got, err)
	}
	unlockConv2 := files.lockConv(string(successor.ConversationID), "test")
	state, _, _, err = files.state(string(successor.ConversationID))
	if err != nil {
		unlockConv2()
		t.Fatal(err)
	}
	count := 0
	for _, line := range state.ordered {
		if line.Kind == factKinds && line.Fact == factRollover {
			count++
		}
	}
	unlockConv2()
	if count != 1 {
		t.Fatalf("rollover facts: %d", count)
	}
}
