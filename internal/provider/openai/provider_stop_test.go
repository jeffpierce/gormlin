package openai

import (
	"context"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenAI's refusal and content-filter wire shapes must end the turn as a named
// stop with the reply text shown, never as a quiet end_turn or an empty reply.
func TestOpenAIStopWireShapesEndAsNamedStops(t *testing.T) {
	cases := []struct{ name, want, text, body string }{
		{"responses refusal", "refusal", "No.",
			`{"type":"response.refusal.delta","item_id":"m","delta":"No."}` + "\n" +
				`{"type":"response.completed","response":{"status":"completed","output":[{"type":"message","content":[{"type":"refusal","refusal":"No."}]}]}}`},
		{"responses content_filter", "content_filter", "Part",
			`{"type":"response.output_text.delta","item_id":"m","delta":"Part"}` + "\n" +
				`{"type":"response.incomplete","response":{"status":"incomplete","incomplete_details":{"reason":"content_filter"},"output":[{"type":"message","content":[{"type":"output_text","text":"Part"}]}]}}`},
		{"chat refusal", "refusal", "No.", `{"choices":[{"delta":{"refusal":"No."},"finish_reason":"stop"}]}`},
		{"chat content_filter", "content_filter", "Part", `{"choices":[{"delta":{"content":"Part"},"finish_reason":"content_filter"}]}`},
	}
	for _, tc := range cases {
		body := "data: " + strings.ReplaceAll(tc.body, "\n", "\n\ndata: ") + "\n\ndata: [DONE]\n\n"
		sink := &recordingSink{}
		req := seam.DispatchRequest{Command: seam.SendCommand{Stream: true}}
		var out seam.DispatchOutcome
		var err error
		if strings.HasPrefix(tc.name, "responses") {
			out, err = (&Adapter{}).responses(context.Background(), req, sink, strings.NewReader(body), out)
		} else {
			out, err = (&Adapter{}).stream(context.Background(), req, sink, strings.NewReader(body), out)
		}
		if err == nil || out.Failure == nil || out.Failure.UnderlyingCause.Type != tc.want || out.TerminalEventType != seam.StreamMessageFailed {
			t.Fatalf("%s: want named %s stop, got err=%v failure=%+v terminal=%s", tc.name, tc.want, err, out.Failure, out.TerminalEventType)
		}
		shown := ""
		for _, ev := range sink.events {
			if ev.EventType == seam.StreamContentDelta && ev.Delta != nil {
				shown += ev.Delta.Blocks[0].Text
			}
		}
		if shown != tc.text || !strings.Contains(out.Failure.Message, "("+tc.want+")") {
			t.Fatalf("%s: shown %q, message %q", tc.name, shown, out.Failure.Message)
		}
	}
}
