package ollama

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A done_reason Gormlin does not accept still fails the turn, and the WARN and
// the typed cause now name the value Ollama sent, bounded by boundedDoneReason:
// a diagnosis of an unknown vendor value needs no guess and no raw provider text.
func TestUnsupportedDoneReasonNamesBoundedValue(t *testing.T) {
	long := strings.Repeat("x", 200)
	cases := []struct {
		name    string
		reason  string
		logged  string
		omitted bool
	}{
		{"vendor token", "unload", "unload", false},
		{"overlong value", long, "omitted", true},
		{"value with a space", "tool calls", "omitted", true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := decoder{req: seam.DispatchRequest{Command: seam.SendCommand{MessageID: "m"}}, sink: &ollamaTestSink{},
				facts: map[string]int64{}, ids: map[seam.OpaqueID]bool{}}
			raw, marshalErr := json.Marshal(map[string]any{
				"message": map[string]any{"role": "assistant", "content": "answer"}, "done": true, "done_reason": c.reason})
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			err := d.chunk(raw)
			var response *ResponseError
			if !errors.As(err, &response) || response.Reason != "unsupported_done_reason" {
				t.Fatalf("chunk() = %v, want unsupported_done_reason", err)
			}
			if response.DoneReason != c.reason || response.DoneReasonKind != "string" {
				t.Fatalf("kept done_reason = %q kind %q", response.DoneReason, response.DoneReasonKind)
			}
			cause := response.DispatchCause()
			if c.omitted {
				if !strings.Contains(cause.Message, "an unrecognized done_reason value") || strings.Contains(cause.Message, c.reason) {
					t.Fatalf("cause = %q", cause.Message)
				}
			} else if !strings.Contains(cause.Message, `done_reason "`+c.reason+`"`) {
				t.Fatalf("cause = %q", cause.Message)
			}
			ev := recordInUnit(t, err, func(u *diag.Unit) { noteResponseFailure(u, err) })
			fields := eventFields(ev)
			if c.omitted && strings.Contains(fmt.Sprint(fields, ev.Cause), c.reason) {
				t.Fatalf("event carries the raw value: %v %+v", fields, ev.Cause)
			}
			if ev.Outcome != seam.UnitOutcomeFailed || fields["response_failure"] != "unsupported_done_reason" ||
				fields["done_reason"] != c.logged || fields["done_reason_kind"] != "string" ||
				fields["done_reason_value_omitted"] != fmt.Sprint(c.omitted) || fields["done_reason_bytes"] != fmt.Sprint(len(c.reason)) ||
				ev.Cause.Type != "unsupported_done_reason" {
				t.Fatalf("event = %s %v %+v", ev.Outcome, fields, ev.Cause)
			}
		})
	}
}
