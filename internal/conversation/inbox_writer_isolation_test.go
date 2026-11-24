package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func assertInboxQueueFactCount(t *testing.T, s *Store, conversation, item seam.OpaqueID, want int) {
	t.Helper()
	rows, err := s.strictInboxClaimHistory(context.Background(), conversation, factInboxQueue)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, raw := range rows {
		var line inboxQueueLine
		if err := json.Unmarshal(raw, &line); err != nil {
			t.Fatal(err)
		}
		if line.ItemID == item {
			count++
		}
	}
	if count != want {
		t.Fatalf("item %s has %d queue facts, want %d", item, count, want)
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

func TestLiveControlAndEditWritersLeaveInboxReadable(t *testing.T) {
	ctx := context.Background()
	s, target, _ := workingTurnInboxFixture(t)
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "principal"}
	req := seam.LiveControlBegin{CommandID: seam.NewOpaqueID(), Action: seam.LiveControlSteer, Target: target,
		Actor: seam.LiveControlActor{PrincipalID: "principal", Endpoint: &endpoint}, Text: "queued control", Mode: "graceful"}
	var first seam.InboxControlSubmission
	observeWrite := func(write func() error, expectedRevision int64) {
		t.Helper()
		entered, release := make(chan struct{}), make(chan struct{})
		restore := holdSiblingInboxSync(t, s, target.Conversation.ConversationID, entered, release)
		done := make(chan error, 1)
		go func() { done <- write() }()
		defer restore()
		defer func() {
			close(release)
			if err := <-done; err != nil {
				t.Error(err)
			}
		}()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("writer did not reach fsync")
		}
		read := make(chan seam.InboxItem, 1)
		go func() {
			item, _ := s.ReadInboxItem(req.CommandID)
			read <- item
		}()
		select {
		case item := <-read:
			if int64(item.Revision) != expectedRevision {
				t.Fatalf("reader saw revision %d during fsync, want %d", item.Revision, expectedRevision)
			}
		case <-time.After(time.Second):
			t.Fatal("reader blocked behind fsync")
		}
	}
	observeWrite(func() error {
		var err error
		first, err = s.SubmitInboxControl(ctx, req)
		return err
	}, 0)
	replay, err := s.SubmitInboxControl(ctx, req)
	if err != nil || replay.Command.ReceiptID != first.Command.ReceiptID || replay.Item.Send.MessageID != first.Item.Send.MessageID {
		t.Fatalf("control replay did not retain item and receipt: %+v %v", replay, err)
	}
	assertInboxQueueFactCount(t, s, first.Item.ConversationID, req.CommandID, 1)
	mutation := seam.InboxMutation{AttachmentCoordinate: first.Owner, ItemID: req.CommandID, ExpectedRevision: first.Item.Revision,
		Content: seam.TextContent("edited control")}
	observeWrite(func() error {
		_, err := s.EditInbox(ctx, mutation, false)
		return err
	}, 1)
	observeWrite(func() error {
		_, err := s.EditInbox(ctx, mutation, true)
		return err
	}, 2)
	item, _ := s.ReadInboxItem(req.CommandID)
	if item.State != "removed" || item.Revision != 3 {
		t.Fatalf("remove was not published: %+v", item)
	}
	assertInboxQueueFactCount(t, s, first.Item.ConversationID, req.CommandID, 3)
	t.Log("live-control replay retained one queue fact and one receipt; edit and remove published their next revisions after fsync")
}
