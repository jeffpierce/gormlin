package ollama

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
		`{"message":{"role":"assistant","content":"partial "},"done":false}`,
		`{"message":{"role":"assistant","content":"story"},"done":false}`,
		`{"message":{"role":"assistant","content":" never sent"},"done":false}`,
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := seam.DispatchRequest{}
	req.Command.Stream = true
	out, _, _, err := (&Adapter{}).decode(ctx, strings.NewReader(strings.Join(frames, "\n")+"\n"), req, cancelOnTextSink{cancel: cancel}, false, nil)
	if err != context.Canceled {
		t.Fatalf("decode error = %v, want context.Canceled", err)
	}
	if out.AssistantContent == nil || len(out.AssistantContent.Blocks) != 1 ||
		out.AssistantContent.Blocks[0].Type != seam.ContentBlockText || out.AssistantContent.Blocks[0].Text != "partial story" {
		t.Fatalf("stopped reply content = %+v, want one text block \"partial story\"", out.AssistantContent)
	}
}
