package anthropic

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// failedRefusingSink accepts the reply's events and refuses message.failed.
type failedRefusingSink struct{}

func (failedRefusingSink) Emit(e seam.StreamEvent) error {
	if e.EventType == seam.StreamMessageFailed {
		return errors.New("sink closed (synthetic)")
	}
	return nil
}

func errorFrameSSE(errorType string) string {
	return strings.Join([]string{
		`event: message_start` + "\n" + `data: {"type":"message_start","message":{"id":"msg-1","usage":{}}}`,
		`event: error` + "\n" + `data: {"type":"error","error":{"type":"` + errorType + `","message":"near ` + reviewPrompt + `"}}`,
	}, "\n\n") + "\n\n"
}

// Re-review (high): an SSE error frame's type reaches the event only when it is
// a documented Anthropic error type; any other is "unrecognized".
func TestSSEErrorTypeIsAKnownValueOnly(t *testing.T) {
	const private = "synthetic_private_type_91c2"
	recs, logs := attemptRecords(t, context.Background(), seam.DispatchRequest{}, reply(200, errorFrameSSE(private)))
	if strings.Contains(logs, private) || strings.Contains(logs, reviewPrompt) {
		t.Fatalf("a record kept provider-worded text: %s", logs)
	}
	if len(recs) != 1 || field(recs[0], "sse.provider_error_type") != "unrecognized" {
		t.Fatalf("records = %d, error type = %v; want one record naming it unrecognized:\n%s", len(recs), field(recs[0], "sse.provider_error_type"), logs)
	}
	if cause, _ := causeOf(recs[0]); cause["type"] != "unrecognized" {
		t.Fatalf("cause type = %v; want unrecognized", cause["type"])
	}
}

// Re-review (medium): when the sink refuses the failure event an error frame
// produced, the attempt still names the typed mid-stream failure (its code,
// phase and retryability), not only the sink error.
func TestSinkRefusalKeepsTypedMidStreamFailure(t *testing.T) {
	recs, logs := attemptRecordsSink(t, context.Background(), seam.DispatchRequest{}, failedRefusingSink{},
		reply(200, errorFrameSSE("overloaded_error")))
	if len(recs) != 1 {
		t.Fatalf("attempt records = %d, want 1:\n%s", len(recs), logs)
	}
	cause, chain := causeOf(recs[0])
	if cause["code"] != string(seam.CodeProviderRejected) || cause["retryability"] != string(seam.RetrySafeAfterBackoff) ||
		cause["type"] != "overloaded_error" || !strings.Contains(chain, "reason=overloaded") {
		t.Fatalf("cause = %v chain=%s; want the typed overloaded failure beside the sink error", cause, chain)
	}
	if recs[0]["outcome"] == "refused" || recs[0]["outcome"] == "completed" {
		t.Fatalf("outcome = %v; a refused sink is not a clean end", recs[0]["outcome"])
	}
}
