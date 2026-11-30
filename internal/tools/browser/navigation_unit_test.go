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
		// Dot (bb944b1): an accepted dispatch is the call's committed effect; the
		// uncorrelated page state is an observation on the event, not a page.
		{seam.BrowserNavigationReceipt{OperationID: "nav-op-3", Action: "back", Outcome: "issued",
			EffectStarted: true, Completion: "not_confirmed", Association: "not_correlated",
			ObservationWait: "timed_out"},
			"INFO", "completed", "committed", ""},
		{seam.BrowserNavigationReceipt{OperationID: "nav-op-4", Action: "reload", Outcome: "dispatch_unconfirmed",
			EffectStarted: true, Completion: "not_confirmed", Association: "not_correlated"},
			"WARN", "completed", "unknown", "dispatch_not_acknowledged"},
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
		if tc.receipt.Outcome == "issued" && (fields["navigation_effect_scope"] != "native_dispatch" ||
			fields["navigation_completion"] != "not_confirmed" || fields["navigation_observation_wait"] != "timed_out" || event["cause"] != nil) {
			t.Errorf("issued: the dispatch scope and the page observation belong on the event: %s", logs.String())
		}
		if strings.Contains(logs.String(), "receipt=true") || strings.Contains(logs.String(), "dispatch settled") {
			t.Errorf("old receipt line still written: %s", logs.String())
		}
	}
}
