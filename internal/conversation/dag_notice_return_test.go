package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A run notice still waiting in a Main that is archived or deleted goes back to
// its run, also when Gormlin closed in between and the inbox finds it at the
// start. Until the run has it, it stays in the queue log.
func TestAnUnreadNoticeOfARemovedMainGoesBackToItsRun(t *testing.T) {
	ctx := context.Background()
	command := func(id seam.OpaqueID) seam.ConversationArchiveCommand {
		return seam.ConversationArchiveCommand{ConversationID: id, By: "operator"}
	}
	for name, remove := range map[string]func(*testing.T, *Store, seam.OpaqueID) error{
		"archive": func(_ *testing.T, s *Store, id seam.OpaqueID) error {
			_, err := s.ArchiveConversation(ctx, command(id))
			return err
		},
		"delete": func(_ *testing.T, s *Store, id seam.OpaqueID) error {
			_, err := s.DeleteConversation(ctx, command(id))
			return err
		},
		"archived before the start": func(t *testing.T, s *Store, id seam.OpaqueID) error {
			_, err := s.transcriptFiles.moveToArchiveWith(string(id), nil, time.Now())
			restartInboxForReplayTest(t, s)
			return err
		},
		"deleted before the start": func(t *testing.T, s *Store, id seam.OpaqueID) error {
			_, err := s.transcriptFiles.removeTranscript(string(id))
			restartInboxForReplayTest(t, s)
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, main, _ := rehomeFixture(t)
			if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), main.ConversationID); err != nil {
				t.Fatal(err)
			}
			hold := seam.InboxDAGHold{RunID: "run", TaskID: "task", HoldID: "hold", Kind: seam.DAGNoticeHold, OwnerID: main.StandingAgentID}
			if err := s.AdmitDAGHoldWake(ctx, ctx, "unread", "test", main, 1, hold, seam.TextContent("Which port?"), "", targetSaved); err != nil {
				t.Fatal(err)
			}
			busy, asked := true, 0
			var returned []seam.OpaqueID
			s.SetDAGNoticeOwner(func(_ context.Context, item seam.OpaqueID, got seam.InboxDAGHold) error {
				if asked++; busy {
					return errors.New("run file is busy")
				}
				if got != hold {
					t.Errorf("handed back %+v", got)
				}
				returned = append(returned, item)
				return nil
			}, nil)
			if err := remove(t, s, main.ConversationID); err != nil {
				t.Fatal(err)
			}
			if asked == 0 || !queueLogOpen(t, s, "unread") {
				t.Fatalf("asked %d times, still saved: %t", asked, queueLogOpen(t, s, "unread"))
			}
			busy = false
			for range 2 {
				if err := s.RestoreDurableInbox(ctx); err != nil {
					t.Fatal(err)
				}
			}
			if len(returned) != 1 || returned[0] != "unread" || queueLogOpen(t, s, "unread") {
				t.Fatalf("returned %v, still saved: %t", returned, queueLogOpen(t, s, "unread"))
			}
			if item, found := s.ReadInboxItem("unread"); found {
				t.Fatalf("the removed Main still has it: %+v", item)
			}
		})
	}
}
