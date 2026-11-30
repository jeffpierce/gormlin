package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/wheel"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// dispatchEvent runs one browser call through Dispatch and returns the result
// and its one unit event.
func dispatchEvent(t *testing.T, f *Family, args string) (tools.ToolResult, map[string]any, string) {
	t.Helper()
	call := tools.ToolCall{ID: "call-1", Name: FamilyName, Arguments: json.RawMessage(args)}
	var logs bytes.Buffer
	ctx, unit := diag.StartUnit(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)),
		diag.UnitSpec{Kind: tools.UnitKindToolRun, Module: seam.ModuleTools})
	result, err := f.Dispatch(ctx, call)
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	tools.RecordCall(unit, call, result)
	unit.End(nil)
	var event map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "unit.end" {
			event = record
		}
	}
	if event == nil {
		t.Fatalf("no unit event: %s", logs.String())
	}
	return result, event, logs.String()
}

// Sol (1) at af18f758: when the tab turns private while the call runs, the
// model reads only the refusal, and the event keeps what the dispatch did.
func TestFinalPrivacyCheckKeepsTheBrowserEffect(t *testing.T) {
	private := func(ctx context.Context, action, _ string) (context.Context, func() error, error) {
		return ctx, func() error { return PrivateRefusal(action, true) }, nil
	}
	issued := seam.BrowserNavigationReceipt{OperationID: "nav-1", Action: "back", Outcome: "issued", EffectStarted: true,
		Completion: "not_confirmed", Association: "not_correlated", ObservedState: seam.BrowserObservation{Title: "private page title"}}
	interrupted := issued
	interrupted.Outcome, interrupted.ErrorCode = "effect_interrupted", "native_dispatch_failed"
	for _, tc := range []struct {
		name, args, effect string
		f                  *Family
	}{
		{"read", `{"action":"list_tabs"}`, "observed", &Family{BeginAction: private,
			ListTabs: func() TabList { return TabList{ActiveTabID: "private page title"} }}},
		{"issued navigation", `{"action":"back"}`, "committed", &Family{BeginAction: private,
			AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil },
			Navigation:    func(context.Context, string, string) seam.BrowserNavigationReceipt { return issued }}},
		{"interrupted navigation", `{"action":"back"}`, "unknown", &Family{BeginAction: private,
			AdmitMutation: func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil },
			Navigation:    func(context.Context, string, string) seam.BrowserNavigationReceipt { return interrupted }}},
	} {
		result, event, logs := dispatchEvent(t, tc.f, tc.args)
		fields, _ := event["fields"].(map[string]any)
		if !strings.Contains(result.Content, "This tab is private") || strings.Contains(result.Content, "private page title") ||
			strings.Contains(logs, "private page title") {
			t.Errorf("%s: withheld text leaked: model %q, logs %s", tc.name, result.Content, logs)
		}
		if event["effect_state"] != tc.effect || fields["response_withheld_type"] != "*browser.Error" {
			t.Errorf("%s: event = %v", tc.name, event)
		}
	}
}

type scrollDOM struct {
	DOM
	reads int
}

func (d *scrollDOM) ReadViewport(context.Context, *seam.BrowserReadContext) (dom.ViewportRead, error) {
	d.reads++
	if d.reads > 1 {
		return dom.ViewportRead{}, errors.New("renderer went away")
	}
	return dom.ViewportRead{ViewportGeometry: dom.ViewportGeometry{Width: 800, Height: 600, MaxScrollY: 2000},
		Context: seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c"}}, nil
}

type scrollHost struct{ BrowserHost }

func (scrollHost) MouseWheel(context.Context, float64, float64, float64, float64) error { return nil }
func (scrollHost) ResolvePixelWheel(_ context.Context, dx, dy int32) (wheel.Resolution, error) {
	return wheel.Resolution{X: wheel.Axis{NativeUnits: dx}, Y: wheel.Axis{NativeUnits: dy}}, nil
}

// Sol (7) at af18f758: a scroll whose wheel went out but whose readback
// failed keeps an unknown effect, never a committed one.
func TestFailedScrollReadbackKeepsTheUnknownEffect(t *testing.T) {
	f := &Family{DOM: &scrollDOM{}, Host: scrollHost{}}
	event := runProbe(t, func(ctx context.Context) (tools.ToolResult, error) {
		return f.scroll(ctx, map[string]any{"direction": "down", "amount": float64(100)})
	})
	cause, _ := event["cause"].(map[string]any)
	if event["effect_state"] != "unknown" || event["level"] != "WARN" || cause["type"] != "readback_unavailable" {
		t.Errorf("event = %v", event)
	}
}
