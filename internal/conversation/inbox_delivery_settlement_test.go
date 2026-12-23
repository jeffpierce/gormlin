package conversation

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestInboxSettlementRetryPreservesWorkingHistory(t *testing.T) {
	ctx := context.Background()
	s, target, cmd := inboxSteerFixture(t)
	files, conversation := s.transcriptFiles, string(target.ConversationID)
	pair := historyTurn(target.ConversationID, 1)
	if _, err := files.AppendCopiedMessages(ctx, conversation, pair); err != nil {
		t.Fatal(err)
	}
	if err := files.AppendFact(ctx, conversation, factHead, makeHead(conversation, "previous-head", 1, pair[1].MessageID, time.Now())); err != nil {
		t.Fatal(err)
	}
	readCommitted := func() historySnapshot {
		t.Helper()
		history, err := files.captureHistory(ctx, seam.ConversationAttachment{ConversationID: target.ConversationID}, historyCursor{}, nil, false)
		if err != nil || len(history.groups) != 1 || history.coordinate.Generation != 1 {
			t.Fatalf("committed transcript: %+v %v", history.coordinate, err)
		}
		return history
	}
	before := readCommitted()
	id, op := cmd.InboxItems[0], seam.NewOpaqueID()
	for _, turn := range []seam.WorkingTurn{
		{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("previous input")},
		{Sequence: 2, Role: seam.WorkingTurnUser, Content: seam.TextContent("correction"),
			ControlLinks: []seam.WorkingTurnControlLink{{InboxItemID: id}}},
	} {
		if err := insertWorkingTurn(ctx, op, turn); err != nil {
			t.Fatal(err)
		}
	}
	defer func() { work.mu.Lock(); delete(work.turns, op); work.mu.Unlock() }()
	if _, ok, err := s.PrepareInboxSteer(ctx, target.ConversationID, op, id); err != nil || !ok {
		t.Fatalf("prepare: %t %v", ok, err)
	}
	f := s.flight()
	f.mu.Lock()
	f.inbox[id].item.Sequence = 2 // tool-round fixture with preceding history
	f.mu.Unlock()
	finish := func() error {
		return s.FinishInbox(ctx, []seam.OpaqueID{id}, op, seam.InboxStateFailed, "provider_refused")
	}
	checkWorking := func(want int) {
		t.Helper()
		work.mu.Lock()
		defer work.mu.Unlock()
		turns := work.turns[op]
		if len(turns) != want || turns[0].turn.Content.Blocks[0].Text != "previous input" {
			t.Fatalf("working history: %+v", turns)
		}
	}
	checkWorking(2)
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	if err := finish(); err != nil {
		t.Fatal(err)
	}
	checkWorking(1)
	// A failed message is kept, failed, so a restart shows it for review.
	lines := queuedLinesFor(t, s, target.ConversationID)
	if !queueLogOpen(t, s, id) || len(lines) == 0 || lines[len(lines)-1].Item.State != seam.InboxStateFailed ||
		lines[len(lines)-1].Item.Cause != "provider_refused" {
		t.Fatalf("the failed message is not kept failed in the inbox queue log: %+v", lines)
	}
	after := readCommitted()
	if after.coordinate != before.coordinate || !reflect.DeepEqual(after.groups, before.groups) {
		t.Fatal("settling changed the earlier committed transcript segment")
	}
	t.Log("settling removed only the linked working turn and kept the failed message in the inbox queue log for review")
}
