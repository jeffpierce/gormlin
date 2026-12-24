package conversation

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// targetSaved is a run that could write where its notice goes.
func targetSaved(seam.OpaqueID) error { return nil }

func TestDAGHoldWakeUsesMainAndSharedReplay(t *testing.T) {
	ctx := context.Background()
	s, main, other := rehomeFixture(t)
	if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), main.ConversationID); err != nil {
		t.Fatal(err)
	}
	hold := seam.InboxDAGHold{RunID: "run", TaskID: "task", HoldID: "hold", Generation: 1, OwnerID: main.StandingAgentID}
	text := "Hold on run Example (run) task build/task: Which branch should I use?"
	logs := &strings.Builder{}
	s.log = slog.New(slog.NewTextHandler(logs, nil))
	for _, sent := range []seam.OpaqueID{"", main.ConversationID} { // the same notice again adds nothing
		if err := s.AdmitDAGHoldWake(ctx, ctx, "notice", "test", other, 1, hold, seam.TextContent(text), sent, targetSaved); err != nil {
			t.Fatal(err)
		}
	}
	if n, again := strings.Count(logs.String(), "DAG hold inbox enqueued"), strings.Count(logs.String(), "DAG hold inbox already has this notice"); n != 1 || again != 1 {
		t.Fatalf("admitted %d times, found again %d times", n, again)
	}

	rows := queuedLinesFor(t, s, main.ConversationID)
	if len(rows) != 1 {
		t.Fatalf("want one queue line for Main, got %+v", rows)
	}
	queue := rows[0]
	if queue.Replay == nil || queue.Replay.Kind != dagHoldWakeProducer || queue.Replay.SourceOwned {
		t.Fatalf("want shared replay queue line, got %+v", queue)
	}

	restartInboxForReplayTest(t, s)
	item := requireSingleReplayItem(t, s, main.ConversationID, queue.ItemID)
	blocks := seam.InboxContent([]seam.InboxItem{item}).Blocks
	if item.Origin != seam.InboxOriginDAGHold || item.DAGHold == nil || *item.DAGHold != hold ||
		len(blocks) != 2 || !strings.Contains(blocks[0].Text, "DAG hold notice") || blocks[1].Text != text {
		t.Fatalf("unexpected replayed hold: %+v, model blocks %+v", item, blocks)
	}
	if items, err := s.PrepareInboxStart(ctx, other.ConversationID); err != nil || len(items) != 0 {
		t.Fatalf("submitting chat received a hold: %+v, %v", items, err)
	}
}

// A notice in a former Main is settled only once its run owes it again.
func TestANoticeInAFormerMainWaitsUntilItsRunHasIt(t *testing.T) {
	ctx := context.Background()
	s, main, other := rehomeFixture(t)
	if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), main.ConversationID); err != nil {
		t.Fatal(err)
	}
	hold := seam.InboxDAGHold{RunID: "run", TaskID: "task", AttemptID: "attempt", Kind: seam.DAGNoticeStalled, OwnerID: main.StandingAgentID}
	if err := s.AdmitDAGHoldWake(ctx, ctx, "former-main-notice", "test", main, 1, hold, seam.TextContent("It has not started."), "", targetSaved); err != nil {
		t.Fatal(err)
	}
	if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), other.ConversationID); err != nil {
		t.Fatal(err)
	}
	state := func() seam.InboxState {
		f := s.flight()
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.inbox["former-main-notice"].item.State
	}
	refuse := true
	var lost []seam.OpaqueID
	s.SetDAGNoticeOwner(func(_ context.Context, item seam.OpaqueID, got seam.InboxDAGHold) error {
		if refuse {
			return errors.New("run file is busy")
		}
		if got != hold {
			t.Errorf("handed back %+v", got)
		}
		lost = append(lost, item)
		return nil
	}, nil)
	if items, err := s.PrepareInboxStart(ctx, main.ConversationID); err != nil || len(items) != 0 || state() != seam.InboxStatePending {
		t.Fatalf("a notice its run could not take back: %+v %v %s", items, err, state())
	}
	refuse = false
	if items, err := s.PrepareInboxStart(ctx, main.ConversationID); err != nil || len(items) != 0 || state() != seam.InboxStateFailed || len(lost) != 1 {
		t.Fatalf("a notice its run took back: %+v %v %s, lost %v", items, err, state(), lost)
	}
}

// A hold answered after its notice was gathered and before it is claimed
// starts no turn, at a turn's start and at a tool call.
func TestANoticeAnsweredBeforeItsClaimIsTakenBack(t *testing.T) {
	for _, boundary := range []string{"next_turn", "tool_round"} {
		t.Run(boundary, func(t *testing.T) {
			ctx := context.Background()
			s, main, _ := rehomeFixture(t)
			if _, _, err := hub.setRoute(ctx, string(main.StandingAgentID), main.ConversationID); err != nil {
				t.Fatal(err)
			}
			answered := false
			s.SetDAGNoticeOwner(nil, func(seam.InboxDAGHold) bool { return answered })
			hold := seam.InboxDAGHold{RunID: "run", TaskID: "task", AttemptID: "attempt", Kind: seam.DAGNoticeHold, HoldID: "hold", OwnerID: main.StandingAgentID}
			if err := s.AdmitDAGHoldWake(ctx, ctx, "answered-notice", "test", main, 1, hold, seam.TextContent("Which port?"), "", targetSaved); err != nil {
				t.Fatal(err)
			}
			items, err := s.PrepareInboxStart(ctx, main.ConversationID)
			if err != nil || len(items) != 1 {
				t.Fatalf("gathered: %+v %v", items, err)
			}
			answered = true
			if boundary == "next_turn" {
				err = s.claimInboxStart(ctx, claimCommand(main, items), seam.NewOpaqueID())
			} else {
				_, err = s.PrepareInboxTurn(ctx, seam.LiveControlTarget{OperationID: seam.NewOpaqueID(), Conversation: main}, 0)
			}
			if err == nil || admissionErrorCause(err) != "inbox_batch_changed" {
				t.Fatalf("the claim of an answered notice: %v", err)
			}
			if item, _ := s.ReadInboxItem("answered-notice"); item.State != seam.InboxStateCancelled || item.Cause != dagNoticeSettled {
				t.Fatalf("the notice is %s (%s)", item.State, item.Cause)
			}
			if items, err = s.PrepareInboxStart(ctx, main.ConversationID); err != nil || len(items) != 0 {
				t.Fatalf("still queued: %+v %v", items, err)
			}
		})
	}
}
