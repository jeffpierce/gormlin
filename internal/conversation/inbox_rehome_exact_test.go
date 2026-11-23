package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRolloverRehomeExactUncertainQueue(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	cmd := localGateCommand(from.ConversationID)
	cmd.InterruptOperationID = seam.NewOpaqueID()
	item, err := s.SubmitInbox(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	rehomed := item
	rehomed.ConversationID = to.ConversationID
	value := inboxQueueLine{Op: inboxLineQueue, ItemID: item.ItemID, Item: &rehomed, Send: rehomed.Send}
	files := s.transcriptFiles
	if err = files.AppendFact(ctx, string(to.ConversationID), factInboxQueue, value); err != nil {
		t.Fatal(err)
	}
	unlockConv1 := files.lockConv(string(to.ConversationID), "test")
	state, _, _, err := files.state(string(to.ConversationID))
	if err != nil {
		unlockConv1()
		t.Fatal(err)
	}
	entry := state.ordered[len(state.ordered)-1].EntryID
	unlockConv1()
	f := s.flight()
	f.mu.Lock()
	r := f.inbox[item.ItemID]
	r.rehome = &inboxRehomeAttempt{from: from.ConversationID, to: to.ConversationID, item: rehomed, phase: "queue", cause: &TranscriptAppendError{ConversationID: string(to.ConversationID), EntryID: entry, MayHaveWritten: true, Err: errors.New("uncertain acknowledgement")}}
	f.mu.Unlock()
	if _, err = s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: cmd.AttachmentCoordinate, ItemID: item.ItemID, ExpectedRevision: item.Revision, Content: seam.TextContent("changed")}, false); err == nil {
		t.Fatal("edited item while its move was uncertain")
	}
	if _, err = s.ListPendingInboxForConversation(ctx, from.ConversationID, ""); err == nil {
		t.Fatal("pending reader omitted unsettled move")
	}
	if moved, err := s.movePendingInbox(ctx, from.ConversationID, to.ConversationID); err != nil || moved != 1 {
		t.Fatalf("retry moved=%d err=%v", moved, err)
	}
	got, ok := s.ReadInboxItem(item.ItemID)
	if !ok || got.ConversationID != to.ConversationID || got.InterruptOperationID != item.InterruptOperationID || got.Send.MessageID != item.Send.MessageID {
		t.Fatalf("changed identity: %+v", got)
	}
	unlockConv2 := files.lockConv(string(to.ConversationID), "test")
	state, _, _, err = files.state(string(to.ConversationID))
	if err != nil {
		unlockConv2()
		t.Fatal(err)
	}
	count := 0
	for _, line := range state.ordered {
		if line.Fact == factInboxQueue {
			count++
		}
	}
	unlockConv2()
	if count != 1 {
		t.Fatalf("duplicate destination queue facts: %d", count)
	}
}

func TestRolloverRehomeExactUncertainSettlement(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	cmd := localGateCommand(from.ConversationID)
	item, err := s.SubmitInbox(ctx, cmd)
	if err != nil {
		t.Fatal(err)
	}
	rehomed := item
	rehomed.ConversationID = to.ConversationID
	files := s.transcriptFiles
	if err = appendInboxQueuedContext(ctx, files, rehomed); err != nil {
		t.Fatal(err)
	}
	if err = appendInboxSettledContext(ctx, files, from.ConversationID, item.ItemID, "rolled_over"); err != nil {
		t.Fatal(err)
	}
	unlockConv3 := files.lockConv(string(from.ConversationID), "test")
	state, _, _, err := files.state(string(from.ConversationID))
	if err != nil {
		unlockConv3()
		t.Fatal(err)
	}
	entry := state.ordered[len(state.ordered)-1].EntryID
	unlockConv3()
	f := s.flight()
	f.mu.Lock()
	f.inbox[item.ItemID].rehome = &inboxRehomeAttempt{from: from.ConversationID, to: to.ConversationID, item: rehomed, phase: "settle", cause: &TranscriptAppendError{ConversationID: string(from.ConversationID), EntryID: entry, MayHaveWritten: true, Err: errors.New("uncertain acknowledgement")}}
	f.mu.Unlock()
	if moved, err := s.movePendingInbox(ctx, from.ConversationID, to.ConversationID); err != nil || moved != 1 {
		t.Fatalf("retry moved=%d err=%v", moved, err)
	}
	unlockConv4 := files.lockConv(string(from.ConversationID), "test")
	state, _, _, err = files.state(string(from.ConversationID))
	if err != nil {
		unlockConv4()
		t.Fatal(err)
	}
	count := 0
	for _, line := range state.ordered {
		if line.Fact != factInboxQueue {
			continue
		}
		var value inboxQueueLine
		if err := json.Unmarshal(line.Value, &value); err != nil {
			unlockConv4()
			t.Fatal(err)
		}
		if value.Op == inboxLineSettle && value.ItemID == item.ItemID {
			count++
		}
	}
	unlockConv4()
	if count != 1 {
		t.Fatalf("duplicate predecessor settlement facts: %d", count)
	}
}
