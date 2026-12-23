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
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type failingReadbackDOM struct{ measuredInputDOM }

func (failingReadbackDOM) ReadPage(context.Context, string, *seam.BrowserReadContext) (dom.PageRead, error) {
	return dom.PageRead{}, errors.New("unused")
}

func (failingReadbackDOM) ReadTargetValue(context.Context, Target, string) (TargetReadback, error) {
	return TargetReadback{}, context.DeadlineExceeded
}

type failingKeyHost struct{ measuredInputHost }

func (failingKeyHost) Key(context.Context, KeyEvent) error {
	return testNativeInputFailure{unconfirmed: true}
}

// runProbe runs one call whose handler is body through Registry.Run and
// returns its one unit event, read from the log.
func runProbe(t *testing.T, body func(context.Context) (tools.ToolResult, error)) map[string]any {
	t.Helper()
	var logs bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	registry := tools.NewRegistry()
	registry.RegisterRich(tools.ToolDefinition{Name: "probe"}, func(ctx context.Context, _ tools.ToolCall) (tools.ToolResult, error) {
		return body(ctx)
	})
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierFull, Source: seam.PermissionTierSourceAdminDefault}})
	if _, err := registry.Run(ctx, tools.ToolCall{ID: "call-probe", Name: "probe"}); err != nil {
		t.Fatalf("Run: %v", err)
	}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "unit.end" {
			return record
		}
	}
	t.Fatalf("no unit event: %s", logs.String())
	return nil
}

// Re-review (B): typed input whose readback failed, or whose keys may have
// reached the page before the action failed, ends with an unknown effect,
// never the observed or committed one a finished call implies.
func TestTypedInputKeepsTheUnknownEffect(t *testing.T) {
	target := Target{Context: seam.BrowserReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "context"},
		ObservedAt: "now"}
	host := measuredInputHost{observe: func(context.Context, string) {}}
	for name, family := range map[string]*Family{
		"readback failed":      &Family{DOM: failingReadbackDOM{measuredInputDOM{target: target}}, Host: host},
		"delivery unconfirmed": &Family{DOM: measuredInputDOM{target: target}, Host: failingKeyHost{host}},
	} {
		event := runProbe(t, func(ctx context.Context) (tools.ToolResult, error) {
			return family.typeIntoSelector(ctx, map[string]any{"selector": "input", "text": "a"})
		})
		cause, _ := event["cause"].(map[string]any)
		if event["effect_state"] != "unknown" || event["level"] != "WARN" {
			t.Errorf("%s: event = %v", name, event)
		}
		if name == "readback failed" && (cause["type"] != "input_readback_failed" || event["outcome"] != "completed") {
			t.Errorf("%s: cause = %v", name, cause)
		}
	}
}

type pageChangingHost struct {
	measuredInputHost
	keys *int
}

func (h pageChangingHost) Key(context.Context, KeyEvent) error {
	if *h.keys++; *h.keys > 3 {
		return testNativeInputFailure{code: "input_document_changed"}
	}
	return nil
}

func TestTypingStopsWhenThePageChanges(t *testing.T) {
	keys := 0
	target := Target{Context: seam.BrowserReadContext{BrowserID: 7, FrameID: "frame", RendererID: "renderer", ContextID: "context"}, ObservedAt: "now"}
	family := &Family{DOM: measuredInputDOM{target: target}, Host: pageChangingHost{measuredInputHost{observe: func(context.Context, string) {}}, &keys}}
	_, err := family.typeIntoSelector(context.Background(), map[string]any{"selector": "input", "text": "secret", "submit": true})
	if keys != 4 || err == nil || !strings.Contains(err.Error(), "The page changed: 3 of 6 characters were sent, the rest was not sent.") {
		t.Fatalf("keys tried = %d, err = %v", keys, err)
	}
}
