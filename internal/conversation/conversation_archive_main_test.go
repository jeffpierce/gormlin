package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An agent's reply archiving the conversation it is writing into is answered at
// once (it cannot wait for itself), and the archive applies when that reply ends.
func TestArchiveFromOwnReplyAppliesAfterIt(t *testing.T) {
	ctx := context.Background()
	s, from, _ := rehomeFixture(t)
	running := string(seam.NewOpaqueID())
	if err := admitDispatchIntent(dispatchIntent{OperationID: running, ConversationID: string(from.ConversationID), State: "accepted", Active: true, AcceptedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { journal.mu.Lock(); delete(journal.intents, running); journal.mu.Unlock() })
	reply, err := s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: from.ConversationID, By: "agent", ActingOperationID: seam.OpaqueID(running)})
	if err != nil || !reply.AppliesAfterReply {
		t.Fatalf("own-reply archive reply=%+v err=%v", reply, err)
	}
	if _, err = readCoordinate(ctx, from.ConversationID); err != nil {
		t.Fatalf("archived while the asking reply was still writing: %v", err)
	}
	updateDispatchIntent(running, func(d *dispatchIntent) { d.Active = false })
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err = readCoordinate(ctx, from.ConversationID); err != nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("archive did not apply after the asking reply ended")
		}
	}
	if _, err = readHistoricalCoordinate(ctx, from.ConversationID); err != nil {
		t.Fatalf("conversation is not in the archive: %v", err)
	}
}

// Archiving or deleting an agent's current (Main) conversation applies, and the
// agent's route moves to a new conversation instead of naming one that left the
// catalog.
func TestArchiveOrDeleteMainMovesTheRoute(t *testing.T) {
	for _, action := range []string{"archive", "delete"} {
		t.Run(action, func(t *testing.T) {
			ctx := context.Background()
			s, from, _ := rehomeFixture(t)
			prime, _, err := ensureRoute(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = hub.setRoute(ctx, string(from.StandingAgentID), from.ConversationID); err != nil {
				t.Fatal(err)
			}
			for _, target := range []seam.OpaqueID{prime.Target.ConversationID, from.ConversationID} {
				cmd := seam.ConversationArchiveCommand{ConversationID: target, By: "operator"}
				if action == "archive" {
					_, err = s.ArchiveConversation(ctx, cmd)
				} else {
					_, err = s.DeleteConversation(ctx, cmd)
				}
				if err != nil {
					t.Fatalf("%s of a Main conversation: %v", action, err)
				}
			}
			for agent, old := range map[seam.OpaqueID]seam.OpaqueID{seam.OpaqueID(StandingAgentID): prime.Target.ConversationID, from.StandingAgentID: from.ConversationID} {
				route, err := agentRoute(ctx, agent)
				if err != nil {
					t.Fatalf("route of %s after %s: %v", agent, action, err)
				}
				if route.Target.ConversationID == old || route.Target.StandingAgentID != agent {
					t.Fatalf("route of %s still names %s or another agent: %+v", agent, old, route.Target)
				}
			}
		})
	}
}
