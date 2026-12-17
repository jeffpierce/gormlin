package anthropic

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type usageRecorder struct{ last seam.UsageObservation }

func (*usageRecorder) BeforeEffect(context.Context, seam.UsageEffect) error { return nil }
func (r *usageRecorder) Observe(_ context.Context, o seam.UsageObservation) error {
	r.last = o
	return nil
}

func servedSSE(model, details string) func(http.ResponseWriter) {
	return reply(200, strings.Join([]string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg-1",` + model + `"usage":{"input_tokens":3,"cache_read_input_tokens":0,"cache_creation_input_tokens":0,"output_tokens":1}}}`,
		`event: content_block_start` + "\n" + `data: {"index":0,"content_block":{"type":"text","text":"x"}}`,
		`event: content_block_stop` + "\n" + `data: {"index":0}`,
		`event: message_delta` + "\n" + `data: {"delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":322` + details + `}}`,
		`event: message_stop` + "\n" + `data: {"type":"message_stop"}`,
	}, "\n\n")+"\n\n")
}

// The reply's own model id and thinking share reach the attempt event and the
// usage ledger; a reply that reports neither says so instead of reading as zero.
func TestServedModelAndThinkingTokensAreRecorded(t *testing.T) {
	const thinking = `,"output_tokens_details":{"thinking_tokens":137}`
	for name, tc := range map[string]struct {
		model, details, served string
		differs                bool
		thinking               any
	}{
		"as requested":   {`"model":"claude-a",`, thinking, "claude-a", false, float64(137)},
		"another model":  {`"model":"claude-b",`, thinking, "claude-b", true, float64(137)},
		"not echoable":   {`"model":"Claude B!",`, thinking, "unrecognized", true, float64(137)},
		"neither":        {``, ``, "", false, "null"},
		"null breakdown": {`"model":"claude-a",`, `,"output_tokens_details":null`, "claude-a", false, "null"},
	} {
		t.Run(name, func(t *testing.T) {
			usage := &usageRecorder{}
			recs, logs := attemptRecords(t, context.Background(), seam.DispatchRequest{UsageObserver: usage,
				Binding: seam.BindingCoordinate{VendorModelID: "claude-a"}}, servedSSE(tc.model, tc.details))
			if len(recs) != 1 {
				t.Fatalf("attempt records = %d, want 1:\n%s", len(recs), logs)
			}
			rec := recs[0]
			if field(rec, "served_model") != tc.served || field(rec, "served_reported") != (tc.served != "") ||
				field(rec, "served_differs") != tc.differs || field(rec, "thinking_tokens") != tc.thinking ||
				field(rec, "output_tokens") != float64(322) {
				t.Fatalf("attempt fields = %v", rec["fields"])
			}
			got := usage.last.Counters
			if (got.ReasoningTokens == nil) != (tc.thinking == "null") || got.ReasoningTokens != nil && *got.ReasoningTokens != 137 {
				t.Fatalf("ledger reasoning tokens = %v, want %v", got.ReasoningTokens, tc.thinking)
			}
			if got.TotalTokens == nil || *got.TotalTokens != 325 {
				t.Fatalf("thinking was added to the total: %v", got.TotalTokens)
			}
		})
	}
}
