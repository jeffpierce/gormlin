package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type nativeTimeout struct{}

func (nativeTimeout) Error() string         { return "timeout" }
func (nativeTimeout) ReadErrorCode() string { return "timeout" }

// captureLogs routes slog's default logger to a buffer at DEBUG for one test
// and returns a counter of records by level and message.
func captureLogs(t *testing.T) func(level, msg string) int {
	t.Helper()
	var buf bytes.Buffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(previous) })
	return func(level, msg string) int {
		n := 0
		for _, line := range strings.Split(buf.String(), "\n") {
			var record map[string]any
			if json.Unmarshal([]byte(line), &record) != nil {
				continue
			}
			if record["level"] == level && (msg == "" || record["msg"] == msg) {
				n++
			}
		}
		return n
	}
}

// F1: a tree that does not arrive within the read budget is an over-time page:
// ERR-BROWSER-TIME-BUDGET at WARN with a hint that can work, not an untyped
// ERROR telling the agent to read the same tree again.
func TestAccessibilityTimeoutIsTimeBudget(t *testing.T) {
	count := captureLogs(t)
	f := &Family{DOM: fixedSnapshotDOM{axErr: &ReadStageError{Stage: "computed_tree", Err: nativeTimeout{}}}}
	_, err := readPageCall(t, f, map[string]any{"action": "read_accessibility_tree"})
	if err == nil {
		t.Fatal("timed-out tree read succeeded")
	}
	for _, want := range []string{CodeTimeBudget, "5000 ms", "computed_tree", "size unknown", "read_page", "selector"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q lacks %q", err.Error(), want)
		}
	}
	if strings.Contains(err.Error(), "read again without a cursor") {
		t.Errorf("refusal still tells the agent to retry the same read: %q", err.Error())
	}
	if w, e := count("WARN", "browser read refused: over the native read time budget"), count("ERROR", ""); w != 1 || e != 0 {
		t.Fatalf("logged WARN=%d ERROR=%d, want 1 and 0", w, e)
	}
}

// invalidatingDOM simulates a main-frame commit landing after the walk but
// before the Put: each of the first `navigations` walks invalidates the tab.
type invalidatingDOM struct {
	fixedSnapshotDOM
	store       *readsnap.Store
	navigations int
	walks       *int
}

func (d invalidatingDOM) ExtractPage(_ context.Context, req dom.ExtractRequest) (string, dom.Extraction, error) {
	*d.walks++
	if *d.walks <= d.navigations {
		d.store.Invalidate("tab:7", readsnap.ReasonNavigated)
	}
	text := "old document"
	if *d.walks > d.navigations {
		text = "new document"
	}
	return "tab:7", dom.Extraction{Kind: req.Kind, Text: text, URL: "https://example.test/",
		Context: seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c"}}, nil
}

// F3: the store refuses a snapshot whose walk raced a navigation; the read
// walks once more, and a second race is a typed cursor_stale, never the old
// document served under fresh cursors.
func TestFreshReadRacingNavigationRereadsOnce(t *testing.T) {
	count := captureLogs(t)
	store, walks := readsnap.New(readsnap.Options{}), 0
	f := &Family{DOM: invalidatingDOM{store: store, navigations: 1, walks: &walks}, Snapshots: store}
	page, err := readPageCall(t, f, map[string]any{"action": "read_page"})
	if err != nil || page["content"] != "new document" || walks != 2 {
		t.Fatalf("one race: content=%v walks=%d err=%v", page["content"], walks, err)
	}
	if n := count("INFO", "browser read served"); n != 1 {
		t.Fatalf("served INFO = %d, want 1", n)
	}
	walks = 0
	f.DOM = invalidatingDOM{store: store, navigations: 5, walks: &walks}
	_, err = readPageCall(t, f, map[string]any{"action": "read_page"})
	if err == nil || !strings.Contains(err.Error(), CodeCursorStale) || !strings.Contains(err.Error(), "navigated") || walks != 2 {
		t.Fatalf("repeated race: walks=%d err=%v", walks, err)
	}
	if n := count("INFO", "browser read refused: tab invalidated during the read"); n != 1 {
		t.Fatalf("refusal INFO = %d, want 1", n)
	}
	if n := count("INFO", "browser read snapshot taken") + count("INFO", "browser read page served"); n != 0 {
		t.Fatalf("readsnap still logs %d INFO lines; the tool owns the call's INFO", n)
	}
}
