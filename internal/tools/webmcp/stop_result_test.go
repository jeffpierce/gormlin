package webmcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/webmcp"
)

// Re-review (A): a call Stopped after the tab went private answers the model
// with only the refusal, and its unit event still carries the delivery audit.
func TestStopAfterPrivateTabKeepsTheDeliveryAudit(t *testing.T) {
	private := webmcp.WithSelectedTab(context.Background(), 3, func() error { return errors.New("the tab is now private") })
	for _, tc := range []struct {
		name                   string
		audit                  webmcp.Audit
		level, outcome, effect string
	}{
		{"after dispatch", webmcp.Audit{Delivery: seam.WebMCPDeliveryDispatched, EffectUncertain: true}, "WARN", "cancelled", "unknown"},
		{"before delivery", webmcp.Audit{Delivery: seam.WebMCPDeliveryNotStarted}, "INFO", "cancelled", "none"},
	} {
		var logs bytes.Buffer
		_, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
			diag.UnitSpec{Kind: tools.UnitKindToolRun, Module: seam.ModuleTools})
		result := stopResult(private, tc.audit, context.Canceled)
		tools.RecordCall(unit, tools.ToolCall{Name: "webmcp"}, result)
		unit.End(nil)
		var event map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &event); err != nil {
			t.Fatalf("%s: %v %s", tc.name, err, logs.String())
		}
		if result.Content != "the tab is now private" || strings.Contains(result.Content, "audit") {
			t.Errorf("%s: model text = %q", tc.name, result.Content)
		}
		if event["level"] != tc.level || event["outcome"] != tc.outcome || event["effect_state"] != tc.effect {
			t.Errorf("%s: event = %s", tc.name, logs.String())
		}
	}
}
