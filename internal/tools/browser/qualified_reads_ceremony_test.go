package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type mismatchedReadbackDOM struct {
	measuredInputDOM
	readback TargetReadback
}

func (m mismatchedReadbackDOM) ReadPage(context.Context, string, *seam.BrowserReadContext) (dom.PageRead, error) {
	return dom.PageRead{}, nil
}

func (m mismatchedReadbackDOM) ReadTargetValue(context.Context, Target, string) (TargetReadback, error) {
	return m.readback, nil
}

func TestDispatchTypedInputIgnoresMismatchedReadback(t *testing.T) {
	target := Target{Context: seam.BrowserReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "context"}, ObservedAt: "now"}
	host := measuredInputHost{observe: func(context.Context, string) {}}
	for _, tc := range []struct {
		name, cause string
		readback    TargetReadback
	}{
		{"context mismatch", "target_context_mismatch", TargetReadback{Context: seam.BrowserReadContext{BrowserID: 8, FrameID: "other-frame", RendererID: "other-renderer", ContextID: "other-context"}, Value: "other", ObservedAt: "now"}},
		{"missing observation time", "observed_at_missing", TargetReadback{Context: target.Context, Value: "other"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			family := &Family{DOM: mismatchedReadbackDOM{measuredInputDOM: measuredInputDOM{target: target}, readback: tc.readback}, Host: host,
				AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }}
			var logs bytes.Buffer
			previous := slog.Default()
			slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
			defer slog.SetDefault(previous)

			result, err := family.Dispatch(context.Background(), tools.ToolCall{ID: "call-1", Arguments: []byte(`{"action":"type_into_selector","selector":"input","text":"typed"}`)})
			if err != nil {
				t.Fatal(err)
			}
			var output actionResult
			if len(result.Blocks) != 1 || json.Unmarshal(result.Blocks[0].Data, &output) != nil {
				t.Fatalf("invalid type result: %+v", result)
			}
			if output.Outcome != "delivered" || output.ReadbackStatus != "unavailable" || result.Failure != nil {
				t.Fatalf("typed action was reported as failed: result=%+v output=%+v", result, output)
			}
			if !strings.Contains(logs.String(), `"cause":"`+tc.cause+`"`) || !strings.Contains(logs.String(), `"receipt":true`) {
				t.Fatalf("readback mismatch cause missing from log: %s", logs.String())
			}
		})
	}
}
