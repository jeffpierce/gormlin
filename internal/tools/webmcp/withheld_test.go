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

type executeHost struct {
	Host
	result webmcp.CallResult
}

func (executeHost) Prepare(context.Context, webmcp.CallRequest) (webmcp.Prepared, error) {
	return webmcp.Prepared{}, nil
}

func (h executeHost) Execute(context.Context, webmcp.Prepared) (webmcp.CallResult, error) {
	return h.result, nil
}

// Sol (1) at af18f758: the final private-tab check withholds the call's
// answer, and the call's one event still says what delivery reached.
func TestFinalPrivacyCheckKeepsTheDeliveryEffect(t *testing.T) {
	for _, tc := range []struct {
		name          string
		result        webmcp.CallResult
		level, effect string
	}{
		{"delivered and finished", webmcp.CallResult{Outcome: seam.WebMCPOutcomeOK, Value: json.RawMessage(`{"secret":"page text"}`),
			Audit: webmcp.Audit{Delivery: seam.WebMCPDeliveryDispatched, Outcome: seam.WebMCPOutcomeOK}}, "INFO", "committed"},
		{"delivery uncertain", webmcp.CallResult{Outcome: seam.WebMCPOutcomeOK, Value: json.RawMessage(`{"secret":"page text"}`),
			Audit: webmcp.Audit{Delivery: seam.WebMCPDeliveryUncertain, EffectUncertain: true, Outcome: seam.WebMCPOutcomeEffectUncertain}}, "ERROR", "unknown"},
	} {
		f := &Family{Host: executeHost{result: tc.result}, AgentsMayAct: func() (bool, string) { return true, "" },
			BeginAction: func(ctx context.Context, _ string) (context.Context, func() error, error) {
				return ctx, func() error { return errors.New("This tab is private and agent access is off.") }, nil
			}}
		call := tools.ToolCall{ID: "call-1", Name: FamilyName, Arguments: json.RawMessage(`{"action":"call","tool":"t","input":{}}`)}
		ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1",
			AcceptedOrigin: &seam.AcceptedOrigin{Kind: "gui"}})
		var logs bytes.Buffer
		ctx, unit := diag.StartUnit(ctx, slog.New(slog.NewJSONHandler(&logs, nil)),
			diag.UnitSpec{Kind: tools.UnitKindToolRun, Module: seam.ModuleTools})
		result, err := f.Dispatch(ctx, call)
		if err != nil {
			t.Fatalf("%s: Dispatch error %v", tc.name, err)
		}
		tools.RecordCall(unit, call, result)
		unit.End(nil)
		var event map[string]any
		if err := json.Unmarshal(bytes.TrimSpace(logs.Bytes()), &event); err != nil {
			t.Fatalf("%s: %v %s", tc.name, err, logs.String())
		}
		fields, _ := event["fields"].(map[string]any)
		if !result.IsError || strings.Contains(result.Content, "page text") || strings.Contains(logs.String(), "page text") {
			t.Errorf("%s: withheld text leaked: model %q, event %s", tc.name, result.Content, logs.String())
		}
		if event["level"] != tc.level || event["effect_state"] != tc.effect || fields["response_withheld_type"] == nil {
			t.Errorf("%s: event = %s", tc.name, logs.String())
		}
	}
}
