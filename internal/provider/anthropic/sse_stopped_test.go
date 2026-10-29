package anthropic

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// cancelOnTextSink is Stop pressed while the reply's text is streaming.
type cancelOnTextSink struct{ cancel context.CancelFunc }

func (s cancelOnTextSink) Emit(e seam.StreamEvent) error {
	if e.EventType == seam.StreamContentDelta && e.Delta != nil && len(e.Delta.Blocks) > 0 && strings.Contains(e.Delta.Blocks[0].Text, "story") {
		s.cancel()
	}
	return nil
}

// A stopped reply's text is canonical content, so the next request replays it
// as the assistant turn instead of merging two user turns.
func TestStoppedStreamReturnsReceivedTextAsCanonicalContent(t *testing.T) {
	frames := []string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg-1","usage":{}}}`,
		`event: content_block_start` + "\n" + `data: {"index":0,"content_block":{"type":"thinking","thinking":""}}`,
		`event: content_block_delta` + "\n" + `data: {"index":0,"delta":{"type":"thinking_delta","thinking":"unsigned"}}`,
		`event: content_block_start` + "\n" + `data: {"index":1,"content_block":{"type":"text","text":"partial "}}`,
		`event: content_block_delta` + "\n" + `data: {"index":1,"delta":{"type":"text_delta","text":"story"}}`,
		`event: content_block_delta` + "\n" + `data: {"index":1,"delta":{"type":"text_delta","text":" never sent"}}`,
	}
	ctx, cancel := context.WithCancel(WithAssistantBinding(context.Background(), thinkingBinding()))
	defer cancel()
	result, err := NewSSECodec(nil).Decode(ctx, strings.NewReader(strings.Join(frames, "\n\n")+"\n\n"), "stream", cancelOnTextSink{cancel: cancel})
	if err != context.Canceled {
		t.Fatalf("decode error = %v, want context.Canceled", err)
	}
	if result.AssistantContent == nil || len(result.AssistantContent.Blocks) != 1 ||
		result.AssistantContent.Blocks[0].Type != seam.ContentBlockText || result.AssistantContent.Blocks[0].Text != "partial story" {
		t.Fatalf("stopped reply content = %+v, want one text block \"partial story\"", result.AssistantContent)
	}
}
