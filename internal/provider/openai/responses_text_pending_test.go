package openai

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Four of five reviewers in the 2026-10-21 bake-off flagged this sequence as a
// silent drop; observed instead: the final pass emits the done-only part once,
// in order. Pinned so a refactor of final() cannot make the worry come true.
// A done-only part arriving while unrelated
// unidentified text is pending must not be dropped.
func TestResponsesDoneOnlyPartWithPendingUnidentifiedText(t *testing.T) {
	stream := `{"type":"response.output_text.delta","delta":"Hi"}` + "\n" +
		`{"type":"response.output_text.done","item_id":"b","content_index":0,"text":"Yo"}` + "\n" +
		`{"type":"response.completed","response":{"status":"completed","output":[` +
		`{"type":"message","content":[{"type":"output_text","text":"Hi"}]},` +
		`{"type":"message","id":"b","content":[{"type":"output_text","text":"Yo"}]}]}}`
	body := "data: " + strings.ReplaceAll(stream, "\n", "\n\ndata: ") + "\n\ndata: [DONE]\n\n"
	sink := &recordingSink{}
	req := seam.DispatchRequest{Command: seam.SendCommand{Stream: true}}
	_, err := (&Adapter{}).responses(context.Background(), req, sink, strings.NewReader(body), seam.DispatchOutcome{})
	shown := ""
	for _, ev := range sink.events {
		if ev.EventType == seam.StreamContentDelta && ev.Delta != nil {
			shown += ev.Delta.Blocks[0].Text
		}
	}
	t.Logf("err=%v shown=%q", err, shown)
	if err != nil || shown != "HiYo" {
		t.Fatalf("want HiYo with no error, got shown=%q err=%v", shown, err)
	}
}
