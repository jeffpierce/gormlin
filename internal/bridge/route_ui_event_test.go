package bridge

import (
	"context"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type uiEventCapture struct {
	mu     sync.Mutex
	levels []slog.Level
}

func (c *uiEventCapture) Enabled(context.Context, slog.Level) bool { return true }
func (c *uiEventCapture) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	c.levels = append(c.levels, r.Level)
	c.mu.Unlock()
	return nil
}
func (c *uiEventCapture) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *uiEventCapture) WithGroup(string) slog.Handler      { return c }

func TestUIEventRouterLogsRedactedSeverityAndModuleSelection(t *testing.T) {
	page := &fakePageChannel{}
	lanes := NewLanes(LaneConfig{}, nil)
	t.Cleanup(func() { _ = lanes.Close(context.Background()) })
	ring := diag.NewRing()
	capture := &uiEventCapture{}
	filter := diag.New(diag.NewRingHandler(ring), capture)
	log := slog.New(filter)
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{PrincipalID: "trusted-principal"}, Lanes: lanes, Log: log}
	Attach(page, deps)

	page.invoke("command", rawEnvelope(t, SchemaUIEvent, "ui-debug-off", map[string]any{
		"level": "debug", "event": "ui.debug.probe", "surface": "admin",
		"principal_id": "page-forgery",
	}))
	waitForPosts(t, page, 1)
	ack, ok := page.snapshot()[0].payload.(outboundPayload)
	if !ok || ack.SchemaVersion != SchemaUIEvent {
		t.Fatalf("successful UI event reply = %#v", page.snapshot()[0].payload)
	}
	if body, ok := ack.Inner.(struct{}); !ok || body != (struct{}{}) {
		t.Fatalf("successful UI event body = %#v, want {}", ack.Inner)
	}
	capture.mu.Lock()
	if len(capture.levels) != 0 {
		t.Fatalf("debug event reached unselected module: %v", capture.levels)
	}
	capture.mu.Unlock()

	filter.SetModules([]string{"ui.events"})
	page.invoke("command", rawEnvelope(t, SchemaUIEvent, "ui-debug-on", map[string]any{"level": "debug", "event": "ui.debug.probe", "surface": "admin"}))
	waitForPosts(t, page, 2)
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		capture.mu.Lock()
		seen := len(capture.levels)
		capture.mu.Unlock()
		if seen == 1 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	capture.mu.Lock()
	debugObserved := false
	for _, level := range capture.levels {
		debugObserved = debugObserved || level == slog.LevelDebug
	}
	capture.mu.Unlock()
	if !debugObserved {
		t.Fatalf("selected ui.events debug record was not observed, levels=%v posts=%+v", capture.levels, page.snapshot())
	}

	filter.SetModules(nil)
	page.invoke("command", rawEnvelope(t, SchemaUIEvent, "ui-warn", map[string]any{
		"level": "warn", "event": "ui.route.failed", "surface": "shell",
		"cause": "request used Bearer abcdefghijklmnop", "fields": map[string]any{"authorization": "Bearer secretsecret", "attempt": 2},
	}))
	waitForPosts(t, page, 3)
	entries, _, _, _, _ := ring.Snapshot(0, 20)
	if len(entries) != 1 {
		t.Fatalf("warn ring entries = %d, want 1", len(entries))
	}
	row := entries[0]
	if row.Module != "ui.events" || row.Attrs["principal_id"] != "trusted-principal" {
		t.Fatalf("host identity/module missing: %+v", row)
	}
	if strings.Contains(row.Cause, "abcdefghijklmnop") || strings.Contains(strings.Join(values(row.Attrs), " "), "secretsecret") {
		t.Fatalf("credential-shaped content reached the diagnostic ring: %+v", row)
	}

	page.invoke("command", rawEnvelope(t, SchemaUIEvent, "ui-invalid", map[string]any{"level": "trace", "event": "invalid"}))
	waitForPosts(t, page, 4)
	invalid, ok := page.snapshot()[3].payload.(errorPayload)
	if !ok || invalid.SchemaVersion != SchemaBridgeError || invalid.Error.Code != seam.CodeProtocolUnqualified {
		t.Fatalf("malformed UI event reply = %#v", page.snapshot()[3].payload)
	}
}

func TestUIEventShellFocusObservationIsFixedTrustedAndDebugSelected(t *testing.T) {
	page := &fakePageChannel{}
	lanes := NewLanes(LaneConfig{}, nil)
	t.Cleanup(func() { _ = lanes.Close(context.Background()) })
	capture := &uiEventCapture{}
	filter := diag.New(diag.NewRingHandler(diag.NewRing()), capture)
	var observed *ShellFocusDOMObservation
	debugSelected := false
	deps := Deps{Endpoint: &seam.SurfaceEndpoint{PrincipalID: "trusted-shell-principal"}, Lanes: lanes, Log: slog.New(filter),
		ShellFocusDebugEnabled: func() bool { return debugSelected },
		ShellFocusObservation: func(_ context.Context, input ShellFocusDOMObservation) (ShellFocusNativeObservation, error) {
			observed = &input
			return ShellFocusNativeObservation{Readback: "observed", Foreground: "true", FocusedWindow: "top_level",
				ContentFocused: "false", ShellViewFocused: "unavailable"}, nil
		}}
	Attach(page, deps)
	fields := map[string]any{"observation_id": "focus-receipt-1", "point": "pointerup-settled",
		"pointer_type": "mouse", "document_has_focus": true, "active_element_category": "composer",
		"event_trusted": true, "settled": true}
	page.invoke("command", rawEnvelope(t, SchemaUIEvent, "focus-observation-debug-off", map[string]any{
		"level": "debug", "event": shellFocusObservationEvent, "surface": "shell", "fields": fields,
	}))
	waitForPosts(t, page, 1)
	if observed != nil {
		t.Fatalf("unselected shell debug observation ran native readback: %+v", observed)
	}
	filter.SetModules([]string{"shell"})
	debugSelected = true
	page.invoke("command", rawEnvelope(t, SchemaUIEvent, "focus-observation", map[string]any{
		"level": "debug", "event": shellFocusObservationEvent, "surface": "shell", "fields": fields,
		"principal_id": "page-forgery",
	}))
	waitForPosts(t, page, 2)
	if observed == nil || observed.ObservationID != "focus-receipt-1" || observed.Point != "pointerup-settled" ||
		observed.ActiveElement != "composer" || !observed.DocumentFocus || !observed.EventTrusted || !observed.Settled {
		t.Fatalf("native observer input = %+v", observed)
	}
	capture.mu.Lock()
	debugLogged := len(capture.levels) > 0 && capture.levels[len(capture.levels)-1] == slog.LevelDebug
	capture.mu.Unlock()
	if !debugLogged {
		t.Fatalf("selected shell debug observation was not logged: %v", capture.levels)
	}

	page.invoke("command", rawEnvelope(t, SchemaUIEvent, "focus-observation-invalid", map[string]any{
		"level": "debug", "event": shellFocusObservationEvent, "surface": "admin", "fields": fields,
	}))
	waitForPosts(t, page, 3)
	if observed.Point != "pointerup-settled" {
		t.Fatalf("non-shell UI event invoked native observer: %+v", observed)
	}
}

func values(fields map[string]string) []string {
	out := make([]string, 0, len(fields))
	for _, value := range fields {
		out = append(out, value)
	}
	return out
}
