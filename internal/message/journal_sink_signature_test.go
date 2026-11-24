package message

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type boundedFrameJournal struct{ payload []byte }

func (*boundedFrameJournal) BeginDispatch(context.Context, seam.SendCommand, seam.Accepted) error {
	return nil
}
func (*boundedFrameJournal) MarkDispatchStarted(context.Context, seam.OpaqueID) error { return nil }
func (j *boundedFrameJournal) AppendFrame(_ context.Context, frame seam.ConversationFrame) (seam.ConversationFrame, error) {
	if len(frame.Payload) > 8<<20 {
		return frame, errors.New("journal frame exceeds 8 MiB")
	}
	j.payload = append([]byte(nil), frame.Payload...)
	frame.FrameID = "frame-1"
	return frame, nil
}
func (*boundedFrameJournal) ReadFrames(context.Context, seam.AttachmentCoordinate, int64, int) (seam.ConversationFramePage, error) {
	return seam.ConversationFramePage{}, nil
}
func (*boundedFrameJournal) AcknowledgeFrames(context.Context, seam.AttachmentCoordinate, int64) error {
	return nil
}
func (*boundedFrameJournal) HydrateConversation(context.Context, seam.ConversationHydrateRequest) (seam.ConversationHydration, error) {
	return seam.ConversationHydration{}, nil
}

func TestJournalStreamImageOmitsLargeOpaqueSignature(t *testing.T) {
	signature := strings.Repeat("s", (8<<20)+1)
	journal, down := &boundedFrameJournal{}, &fakeSink{}
	sink := newJournalSink(down, journal, seam.SendCommand{ConversationID: "conversation"}, &opState{operationID: "operation"})
	image := seam.ContentBlock{Type: seam.ContentBlockImage, ProviderPart: &seam.ProviderPartState{Signature: signature}}
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta,
		Delta: &seam.Content{Blocks: []seam.ContentBlock{image}}}); err != nil {
		t.Fatalf("bounded stream frame refused: %v", err)
	}
	var persisted seam.StreamEvent
	if err := json.Unmarshal(journal.payload, &persisted); err != nil {
		t.Fatal(err)
	}
	if len(persisted.Delta.Blocks) != 1 || persisted.Delta.Blocks[0].ProviderPart != nil {
		t.Fatal("opaque signature entered the durable presentation frame")
	}
	_, streamed, _, _ := down.snapshot()
	if len(streamed) != 1 || len(streamed[0].Delta.Blocks) != 1 || streamed[0].Delta.Blocks[0].ProviderPart != nil {
		t.Fatal("presentation delivery did not keep the image while omitting its opaque state")
	}
}
