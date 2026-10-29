package gemini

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
	chunk := func(part string) string {
		return `data: {"candidates":[{"content":{"role":"model","parts":[` + part + `]}}]}`
	}
	frames := []string{
		chunk(`{"text":"pondering","thought":true}`),
		chunk(`{"text":"partial "}`),
		chunk(`{"text":"story"}`),
		chunk(`{"text":" never sent"}`),
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := seam.DispatchRequest{}
	req.Command.Stream = true
	d := newDecoder(req, cancelOnTextSink{cancel: cancel}, testBinding(), "")
	err := d.run(ctx, strings.NewReader(strings.Join(frames, "\n\n")+"\n\n"))
	if err != context.Canceled {
		t.Fatalf("decode error = %v, want context.Canceled", err)
	}
	blocks := []seam.ContentBlock(nil)
	if d.out.AssistantContent != nil {
		blocks = d.out.AssistantContent.Blocks
	}
	var got string
	for _, b := range blocks {
		if b.Type != seam.ContentBlockText {
			t.Fatalf("stopped reply carries a %q block, want text only", b.Type)
		}
		got += b.Text
	}
	if got != "partial story" {
		t.Fatalf("stopped reply content = %q, want \"partial story\"", got)
	}
}
