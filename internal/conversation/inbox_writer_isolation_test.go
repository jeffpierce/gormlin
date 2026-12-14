package conversation

import (
	"context"
	"errors"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// assertInboxQueueLineCount counts the inbox queue log lines (queued and
// settled) of one item.
func assertInboxQueueLineCount(t *testing.T, s *Store, _, item seam.OpaqueID, want int) {
	t.Helper()
	count := 0
	for _, line := range queueLogLines(t, s) {
		if line.ItemID == item {
			count++
		}
	}
	if count != want {
		t.Fatalf("item %s has %d queue log lines, want %d", item, count, want)
	}
}

func TestInboxMutationWriteFailureReleasesExactRecord(t *testing.T) {
	ctx := context.Background()
	s, target, items := claimFixture(t)
	var goal seam.InboxItem
	for _, item := range items {
		if item.Origin == "goal" {
			goal = item
			break
		}
	}
	if goal.ItemID == "" {
		t.Fatal("fixture has no goal wake")
	}
	request := seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: target.ConversationID}, ItemID: goal.ItemID}
	cause := errors.New("injected transcript write failure")
	original := transcriptFileWrite
	transcriptFileWrite = func(_ *os.File, _ []byte) (int, error) { return 0, cause }
	_, err := s.EditInbox(ctx, request, true)
	transcriptFileWrite = original
	var typed *TranscriptAppendError
	if !errors.As(err, &typed) || !errors.Is(err, cause) || typed.MayHaveWritten || typed.ConversationID != string(target.ConversationID) {
		t.Fatalf("mutation result lost exact typed write failure: %v", err)
	}
	current, _ := s.ReadInboxItem(goal.ItemID)
	if !sameJSON(current, goal) {
		t.Fatalf("failed withdrawal published a change: %+v", current)
	}
	t.Logf("failed withdrawal returned %T with may_have_written=%t and left the original row pending", typed, typed.MayHaveWritten)
	removed, err := s.EditInbox(ctx, request, true)
	if err != nil || removed.State != "removed" || removed.Revision != goal.Revision+1 {
		t.Fatalf("withdrawal did not recover: %+v %v", removed, err)
	}
	t.Logf("next withdrawal published revision %d in state %s", removed.Revision, removed.State)
}

// A live control's queued item replays with its receipt; its edit and its
// removal publish their next revisions and leave their lines in the inbox
// queue log.
func TestLiveControlAndEditWritersLeaveInboxReadable(t *testing.T) {
	ctx := context.Background()
	s, target, _ := workingTurnInboxFixture(t)
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}
	req := seam.LiveControlBegin{CommandID: seam.NewOpaqueID(), Action: seam.LiveControlSteer, Target: target,
		Actor: seam.LiveControlActor{PrincipalID: "principal", Endpoint: &endpoint}, Text: "queued control", Mode: "graceful"}
	first, err := s.SubmitInboxControl(ctx, req)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.SubmitInboxControl(ctx, req)
	if err != nil || replay.Command.ReceiptID != first.Command.ReceiptID || replay.Item.Send.MessageID != first.Item.Send.MessageID {
		t.Fatalf("control replay did not retain item and receipt: %+v %v", replay, err)
	}
	assertInboxQueueLineCount(t, s, first.Item.ConversationID, req.CommandID, 1)
	mutation := seam.InboxMutation{AttachmentCoordinate: first.Owner, ItemID: req.CommandID, ExpectedRevision: first.Item.Revision,
		Content: seam.TextContent("edited control")}
	if _, err := s.EditInbox(ctx, mutation, false); err != nil {
		t.Fatal(err)
	}
	if item, _ := s.ReadInboxItem(req.CommandID); item.Revision != 2 || item.Content.Blocks[0].Text != "edited control" {
		t.Fatalf("edit was not published: %+v", item)
	}
	assertInboxQueueLineCount(t, s, first.Item.ConversationID, req.CommandID, 2)
	mutation.ExpectedRevision = 2
	if _, err := s.EditInbox(ctx, mutation, true); err != nil {
		t.Fatal(err)
	}
	item, _ := s.ReadInboxItem(req.CommandID)
	if item.State != "removed" || item.Revision != 3 {
		t.Fatalf("remove was not published: %+v", item)
	}
	if queueLogOpen(t, s, req.CommandID) {
		t.Fatal("the removed control is still open in the inbox queue log")
	}
}
