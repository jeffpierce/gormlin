package message

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Send now whose queue line cannot be written still cancels the running turn:
// the cancel is issued when the message is queued in memory, before the write.
type sendNowWriteFailsStore struct {
	seam.MessageStore
	seam.InboxStore
	cancelledAtWrite *atomic.Bool
	cancelled        *atomic.Bool
}

func (s *sendNowWriteFailsStore) SubmitInbox(_ context.Context, cmd seam.InboxSubmit) (seam.InboxItem, error) {
	cmd.OnQueued()
	s.cancelledAtWrite.Store(s.cancelled.Load())
	return seam.InboxItem{}, errors.New("disk full")
}

func TestSendNowCancelsBeforeTheQueueLineIsWritten(t *testing.T) {
	var cancelled, cancelledAtWrite atomic.Bool
	op := &opState{conversationID: "conv", operationID: "running", cancelFunc: func() { cancelled.Store(true) }}
	a := &Authority{store: &sendNowWriteFailsStore{cancelledAtWrite: &cancelledAtWrite, cancelled: &cancelled}, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		inFlight: map[seam.OpaqueID]*opState{op.operationID: op}}
	_, err := a.SubmitInbox(context.Background(), seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: "conv"},
		ItemID: "item", Content: seam.TextContent("hello"), Mode: "interrupt", ExactTarget: true})
	if err == nil {
		t.Fatal("the failed write must reach the caller")
	}
	if !cancelledAtWrite.Load() || !cancelled.Load() {
		t.Fatalf("turn cancelled before the write=%t at all=%t", cancelledAtWrite.Load(), cancelled.Load())
	}
}

type interruptCaptureStore struct {
	seam.MessageStore
	capture seam.InboxInterruptCapture
}

func (s *interruptCaptureStore) CapturePendingInboxInterrupt(context.Context, seam.AttachmentCoordinate, seam.OpaqueID) (seam.InboxInterruptCapture, error) {
	return s.capture, nil
}

// Stop with intent=interrupt cancels whether or not the capture found a pending item.
func TestStopInterruptCancelsWithNoPendingItem(t *testing.T) {
	var cancelled atomic.Bool
	op := &opState{conversationID: "conv", operationID: "running", cancelFunc: func() { cancelled.Store(true) }}
	a := &Authority{store: &interruptCaptureStore{}, log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		inFlight: map[seam.OpaqueID]*opState{op.operationID: op}}
	outcome, target, _, err := a.StopConversationDecided(context.Background(), seam.AttachmentCoordinate{ConversationID: "conv"}, seam.InboxStopIntentInterrupt)
	if err != nil || target != "running" || outcome == seam.CancelNotFound || !cancelled.Load() {
		t.Fatalf("outcome=%s target=%s err=%v cancelled=%t", outcome, target, err, cancelled.Load())
	}
}
