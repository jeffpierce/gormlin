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
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// fixedSnapshotDOM serves one fixed page and tree, or a fixed AX error.
type fixedSnapshotDOM struct {
	text  string
	axErr error
}

func (d fixedSnapshotDOM) SnapshotOwner(context.Context) (string, error) { return "tab:7", nil }
func (d fixedSnapshotDOM) ExtractPage(_ context.Context, req dom.ExtractRequest) (string, dom.Extraction, error) {
	return "tab:7", dom.Extraction{Kind: req.Kind, Text: d.text, URL: "https://example.test/",
		Context: seam.BrowserReadContext{BrowserID: 1, FrameID: "f", RendererID: "r", ContextID: "c"}}, nil
}
func (d fixedSnapshotDOM) ExtractAccessibility(context.Context) (string, dom.AccessibilityExtraction, error) {
	return "", dom.AccessibilityExtraction{}, d.axErr
}
func (fixedSnapshotDOM) Snapshot(context.Context) ([]SnapshotElement, error) { return nil, nil }
func (fixedSnapshotDOM) Text(context.Context) (string, error)                { return "", nil }
func (fixedSnapshotDOM) ResolveTarget(context.Context, string) (Target, error) {
	return Target{}, errors.New("unused")
}

func readPageCall(t *testing.T, f *Family, args map[string]any) (map[string]any, error) {
	t.Helper()
	raw, _ := json.Marshal(args)
	result, err := f.Dispatch(context.Background(), tools.ToolCall{ID: "c", Arguments: raw})
	if err != nil {
		return nil, err
	}
	var payload map[string]any
	if err := json.Unmarshal(result.Blocks[0].Data, &payload); err != nil {
		t.Fatal(err)
	}
	return payload, nil
}

// The cursor wire: forward pages join to the whole text, from_end plus
// prev_cursor walks back to 0, and refused cursors carry their tool codes.
func TestReadPageCursorWire(t *testing.T) {
	text := strings.Repeat("word \U0001F600 ", 9000) // 72,000 UTF-16 units, surrogate pairs throughout
	store := readsnap.New(readsnap.Options{})
	f := &Family{DOM: fixedSnapshotDOM{text: text}, Snapshots: store}
	page, err := readPageCall(t, f, map[string]any{"action": "read_page"})
	if err != nil {
		t.Fatal(err)
	}
	if page["total_chars"].(float64) != 72000 || page["prev_cursor"] != nil {
		t.Fatalf("first page: total_chars=%v prev_cursor=%v", page["total_chars"], page["prev_cursor"])
	}
	joined := page["content"].(string)
	for page["next_cursor"] != nil {
		if page, err = readPageCall(t, f, map[string]any{"action": "read_page", "cursor": page["next_cursor"]}); err != nil {
			t.Fatal(err)
		}
		joined += page["content"].(string)
	}
	if joined != text {
		t.Fatalf("forward pages do not join to the text (%d vs %d bytes)", len(joined), len(text))
	}
	tail, err := readPageCall(t, f, map[string]any{"action": "read_page", "from_end": true, "limit": 30000})
	if err != nil || tail["end"].(float64) != 72000 || tail["next_cursor"] != nil {
		t.Fatalf("from_end: %v %v", tail, err)
	}
	back := tail["content"].(string)
	for tail["prev_cursor"] != nil {
		if tail, err = readPageCall(t, f, map[string]any{"action": "read_page", "cursor": tail["prev_cursor"]}); err != nil {
			t.Fatal(err)
		}
		back = tail["content"].(string) + back
	}
	if back != text || tail["position"].(float64) != 0 {
		t.Fatalf("backward pages do not join to the text")
	}
	fresh, _ := readPageCall(t, f, map[string]any{"action": "read_page"})
	cursor := fresh["next_cursor"].(string)
	_, err = readPageCall(t, f, map[string]any{"action": "read_page", "cursor": cursor[:len(cursor)-1] + "x"})
	if err == nil || !strings.Contains(err.Error(), CodeCursorInvalid) {
		t.Fatalf("tampered cursor: %v", err)
	}
	_, err = readPageCall(t, f, map[string]any{"action": "read_page", "format": "elements", "cursor": cursor})
	if err == nil || !strings.Contains(err.Error(), CodeCursorInvalid) || !strings.Contains(err.Error(), "wrong_kind") {
		t.Fatalf("text cursor on elements: %v", err)
	}
	store.Invalidate("tab:7", readsnap.ReasonNavigated)
	_, err = readPageCall(t, f, map[string]any{"action": "read_page", "cursor": cursor})
	if err == nil || !strings.Contains(err.Error(), CodeCursorStale) || !strings.Contains(err.Error(), "navigated") {
		t.Fatalf("cursor after navigation: %v", err)
	}
}

type tooLarge struct{}

func (tooLarge) Error() string         { return "result_too_large" }
func (tooLarge) ReadErrorCode() string { return "result_too_large" }
func (tooLarge) ReadSize() (int, int)  { return 60 << 20, 48 << 20 }

func TestAccessibilityNativeCapIsSizeLimit(t *testing.T) {
	f := &Family{DOM: fixedSnapshotDOM{axErr: tooLarge{}}}
	_, err := readPageCall(t, f, map[string]any{"action": "read_accessibility_tree"})
	if err == nil || !strings.Contains(err.Error(), CodeSizeLimit) || !strings.Contains(err.Error(), "62914560 bytes") {
		t.Fatalf("over-cap tree: %v", err)
	}
}

// The schema and description are the agent's only manual for paging.
func TestReadPagingSchemaAndDescription(t *testing.T) {
	def := FamilyDefinition()
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(def.InputSchema, &schema); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"cursor", "from_end", "limit", "offset", "selector"} {
		if _, ok := schema.Properties[key]; !ok {
			t.Errorf("schema lacks %s", key)
		}
	}
	for _, stale := range []string{"300000", "next_offset", "up to 20000 characters"} {
		if strings.Contains(def.Description, stale) || strings.Contains(string(def.InputSchema), stale) {
			t.Errorf("description still says %q", stale)
		}
	}
	for _, want := range []string{"next_cursor", "prev_cursor", "from_end", "total_chars", "total_items", "snapshot_age_ms",
		CodeCursorStale, CodeCursorInvalid, CodeSizeLimit, CodeTimeBudget, CodeSelectorNoMatch, CodeSelectorInvalid,
		CodeSelectorUnsupported, "expired", "evicted", "navigated", "closed", "unknown", "8 MiB", "48 MiB"} {
		if !strings.Contains(def.Description, want) {
			t.Errorf("description does not name %q", want)
		}
	}
}

type modeSnapshotDOM struct {
	fixedSnapshotDOM
	extraction dom.Extraction
	private    bool
}

func (d *modeSnapshotDOM) ExtractPage(_ context.Context, req dom.ExtractRequest) (string, dom.Extraction, error) {
	e := d.extraction
	e.Kind = req.Kind
	return "tab:" + e.Context.ContextID, e, nil
}

func TestReadPageChangeKeepsPrivateURLOutOfDiagnosticsAndNextTab(t *testing.T) {
	var logs bytes.Buffer
	original := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(original) })
	d := &modeSnapshotDOM{private: true, extraction: dom.Extraction{Text: "fixture",
		URL:     "https://account@private.example.test/first-path?query-fixture#first-frag",
		Context: seam.BrowserReadContext{BrowserID: 1, FrameID: "frame", ContextID: "private"}}}
	f := &Family{DOM: d, Snapshots: readsnap.New(readsnap.Options{}), BeginAction: func(ctx context.Context, _, _ string) (context.Context, func() error, error) {
		if d.private {
			ctx = WithPrivateReadMetadata(ctx)
		}
		return ctx, nil, nil
	}}
	call := func() map[string]any {
		t.Helper()
		result, err := readPageCall(t, f, map[string]any{"action": "read_page"})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	if got := call(); got["url"] != d.extraction.URL || got["page_changed"] != nil {
		t.Fatalf("authorized private read should still return its own URL, no prior page: %+v", got)
	}
	d.extraction.URL = "https://private.example.test/second-path?query-fixture#second-frag"
	if got := call(); got["page_changed"] != "The page changed since your last read." {
		t.Fatalf("same-document private move should be noted without its former URL: %+v", got)
	}
	if got := call(); got["page_changed"] != nil {
		t.Fatalf("unchanged page should not trigger another note: %+v", got)
	}
	d.private = false
	d.extraction = dom.Extraction{URL: "https://normal.example.test/", Text: "fixture",
		Context: seam.BrowserReadContext{BrowserID: 2, ContextID: "normal"}}
	if got := call(); got["page_changed"] != "The page changed since your last read." {
		t.Fatalf("next tab should not receive Private URL metadata: %+v", got)
	}
	captured := logs.String()
	if !strings.Contains(captured, "previous_url=https://private.example.test") ||
		!strings.Contains(captured, "url=https://normal.example.test/") {
		t.Fatalf("missing origin-only transition receipt: %s", captured)
	}
	for _, forbidden := range []string{"account@", "first-path", "query-fixture", "first-frag", "second-path", "second-frag"} {
		if strings.Contains(captured, forbidden) {
			t.Fatalf("private component %q escaped into diagnostics: %s", forbidden, captured)
		}
	}
}
