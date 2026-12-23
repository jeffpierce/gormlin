package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type testNativeInputFailure struct {
	code        string
	unconfirmed bool
}

func (e testNativeInputFailure) Error() string                  { return "native input failed" }
func (e testNativeInputFailure) RefusalCode() string            { return e.code }
func (e testNativeInputFailure) InputDeliveryUnconfirmed() bool { return e.unconfirmed }

func TestHostInputErrorPreservesEffectUncertainty(t *testing.T) {
	for _, tc := range []struct {
		name, code, message string
		cause               testNativeInputFailure
	}{
		{"before dispatch", CodeInputRefused, "Earlier input in this action may have reached the page.",
			testNativeInputFailure{code: "native_input_host_unavailable"}},
		{"partial native unit", CodeUnknown, "some input in the unit may have reached the page", testNativeInputFailure{}},
		{"no renderer acknowledgement", CodeInputDeliveryUnconfirmed,
			"The input may have reached the page. Check the page before acting again.",
			testNativeInputFailure{unconfirmed: true}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := hostInputError("type_into_selector", "host-injected type failed", fmt.Errorf("key event failed: %w", tc.cause))
			if err.Code != tc.code || !strings.Contains(err.Message, tc.message) || !errors.Is(err, tc.cause) {
				t.Fatalf("error = %#v, want code %q, message containing %q, and native cause", err, tc.code, tc.message)
			}
		})
	}
}

type measuredInputDOM struct {
	DOM
	target Target
}

func (d measuredInputDOM) ResolveTarget(context.Context, string) (Target, error) {
	return d.target, nil
}

type measuredInputHost struct {
	BrowserHost
	observe func(context.Context, string)
}

func (h measuredInputHost) ConfirmsInputDelivery() bool { return true }

func (h measuredInputHost) MouseMove(ctx context.Context, _, _ float64) error {
	h.observe(ctx, "move")
	return nil
}

func (h measuredInputHost) MouseClick(ctx context.Context, _, _ float64) error {
	h.observe(ctx, "click")
	return nil
}

func (h measuredInputHost) Key(ctx context.Context, event KeyEvent) error {
	if event.IsEnter {
		h.observe(ctx, "enter")
	} else {
		h.observe(ctx, string(event.Character))
	}
	return nil
}

func TestTypeIntoSelectorLineBreaks(t *testing.T) {
	for _, tc := range []struct {
		name, text, units string
		singleLine        bool
	}{
		{"one line refuses LF", "ab\ncd", "", true},
		{"one line refuses CRLF", "ab\r\n", "", true},
		{"one line refuses CR", "\rab", "", true},
		{"one line takes text without a break", "ab", "move click a b", true},
		{"many lines take each break once", "a\r\nb\nc\rd\n\r\n", `move click a \r b \r c \r d \r \r`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			target := Target{SingleLine: tc.singleLine, ObservedAt: "now",
				Context: seam.BrowserReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "context"}}
			var received []string
			family := Family{DOM: measuredInputDOM{target: target}, Host: measuredInputHost{observe: func(_ context.Context, unit string) {
				received = append(received, strings.NewReplacer("\r", `\r`, "\n", `\n`).Replace(unit))
			}}}
			_, err := family.typeIntoSelector(context.Background(), map[string]any{"selector": "#f", "text": tc.text})
			if got := strings.Join(received, " "); got != tc.units {
				t.Errorf("input units = %q, want %q", got, tc.units)
			}
			var refusal *Error
			refused := errors.As(err, &refusal) && refusal.Code == "ERR-BROWSER-INPUT-LINE-BREAK" && !refusal.EffectUncertain() &&
				strings.Contains(refusal.Message, "submit:true")
			if refused != (tc.units == "") || !refused && err != nil {
				t.Errorf("error = %v, want refused %t", err, tc.units == "")
			}
		})
	}
}

func TestTypeIntoSelectorBindsMeasuredDocument(t *testing.T) {
	target := Target{
		Context:    seam.BrowserReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "context"},
		ObservedAt: "now",
	}
	var dispatchID string
	var received []string
	family := Family{DOM: measuredInputDOM{target: target}, Host: measuredInputHost{observe: func(ctx context.Context, unit string) {
		received = append(received, unit)
		if expected, ok := seam.BrowserInputContext(ctx); !ok || expected != target.Context {
			t.Fatalf("%s got context %v (valid %t), want %v", unit, expected, ok, target.Context)
		}
		dispatch, ok := diag.DispatchFrom(ctx)
		if !ok || (dispatchID != "" && dispatch.ID != dispatchID) {
			t.Fatalf("%s got dispatch %v, want one common dispatch ID", unit, dispatch)
		}
		dispatchID = dispatch.ID
	}}}
	result, err := family.typeIntoSelector(context.Background(), map[string]any{"selector": "input", "text": "a", "submit": true})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(received, ",") != "move,click,a,enter" {
		t.Fatalf("input units = %v", received)
	}
	var output actionResult
	if len(result.Blocks) != 1 || json.Unmarshal(result.Blocks[0].Data, &output) != nil || output.Outcome != "delivered" {
		t.Fatalf("want delivered outcome, got %s", result.Content)
	}
}
