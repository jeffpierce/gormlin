package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Sol (1): a navigation interrupted after the native dispatch started is a
// host failure with an unknown effect, never a committed navigation; a
// rejected one never reached the browser. The receipt's ids ride on the event.
func TestNavigationEventKeepsTheUncertainEffect(t *testing.T) {
	for _, tc := range []struct {
		receipt                seam.BrowserNavigationReceipt
		level, outcome, effect string
		causeType              string
	}{
		{seam.BrowserNavigationReceipt{OperationID: "nav-op-1", Action: "back", Outcome: "effect_interrupted",
			EffectStarted: true, ErrorCode: "dispatch_interrupted", Completion: "unknown"},
			"ERROR", "failed", "unknown", "dispatch_interrupted"},
		{seam.BrowserNavigationReceipt{OperationID: "nav-op-2", Action: "back", Outcome: "rejected",
			ErrorCode: "no_history", Completion: "not_started"},
			"INFO", "completed", "none", "no_history"},
		{seam.BrowserNavigationReceipt{OperationID: "nav-op-3", Action: "back", Outcome: "issued",
			EffectStarted: true, Completion: "not_confirmed", Association: "not_correlated"},
			"WARN", "completed", "unknown", "navigation_not_confirmed"},
	} {
		var logs bytes.Buffer
		ctx, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
			diag.UnitSpec{Kind: tools.UnitKindToolRun, Module: seam.ModuleTools})
		f := &Family{Navigation: func(context.Context, string, string) seam.BrowserNavigationReceipt { return tc.receipt }}
		result, err := f.navigation(ctx, "back", "")
		if err != nil {
			t.Fatalf("navigation: %v", err)
		}
		tools.RecordCall(unit, tools.ToolCall{Name: "browser"}, result)
		unit.End(nil)
		var event map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &event); err != nil {
			t.Fatalf("one JSON event: %v %s", err, logs.String())
		}
		cause, _ := event["cause"].(map[string]any)
		fields, _ := event["fields"].(map[string]any)
		if event["level"] != tc.level || event["outcome"] != tc.outcome || event["effect_state"] != tc.effect ||
			(tc.causeType != "" && cause["type"] != tc.causeType) || fields["navigation_operation_id"] != string(tc.receipt.OperationID) {
			t.Errorf("%s: event = %s", tc.receipt.Outcome, logs.String())
		}
		if strings.Contains(logs.String(), "receipt=true") || strings.Contains(logs.String(), "dispatch settled") {
			t.Errorf("old receipt line still written: %s", logs.String())
		}
	}
}
