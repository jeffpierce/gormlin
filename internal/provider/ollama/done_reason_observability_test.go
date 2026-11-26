package ollama

import (
	"bytes"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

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
		{"vendor token", "tool_calls", "tool_calls", false},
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
			var buf bytes.Buffer
			logResponseFailure(slog.New(slog.NewJSONHandler(&buf, nil)), err)
			line := buf.String()
			if c.omitted && strings.Contains(line, c.reason) {
				t.Fatalf("WARN carries the raw value: %s", line)
			}
			var record map[string]any
			if unmarshalErr := json.Unmarshal(bytes.TrimSpace(buf.Bytes()), &record); unmarshalErr != nil {
				t.Fatalf("WARN is not one record: %v: %s", unmarshalErr, line)
			}
			if record["msg"] != "ollama response failed" || record["reason"] != "unsupported_done_reason" ||
				record["done_reason"] != c.logged || record["done_reason_kind"] != "string" ||
				record["done_reason_value_omitted"] != c.omitted || record["done_reason_bytes"] != float64(len(c.reason)) {
				t.Fatalf("WARN fields = %s", line)
			}
		})
	}
}
