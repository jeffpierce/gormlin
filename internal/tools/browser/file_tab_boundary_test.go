package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/capture"
	"github.com/jeffpierce/gormlin/internal/browser/dom"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// documentDOM serves a page whose walk reports walked, and moves the bound
// document to next while it is read.
type documentDOM struct {
	fixedSnapshotDOM
	bound  *string
	next   string
	walked *string
}

func (d documentDOM) ExtractPage(ctx context.Context, req dom.ExtractRequest) (string, dom.Extraction, error) {
	if d.next != "" {
		*d.bound = d.next
	}
	owner, extraction, err := d.fixedSnapshotDOM.ExtractPage(ctx, req)
	extraction.URL = *d.bound
	if d.walked != nil {
		extraction.URL = *d.walked
	}
	return owner, extraction, err
}

func fileTabURL(path string) string {
	slashed := filepath.ToSlash(path)
	if !strings.HasPrefix(slashed, "/") {
		slashed = "/" + slashed
	}
	return "file://" + slashed
}

type fileTabFixture struct {
	project, outside string
	inURL, outURL    string
	ctx              context.Context
}

func newFileTabFixture(t *testing.T) fileTabFixture {
	t.Helper()
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	fx := fileTabFixture{project: filepath.Join(base, "project"), outside: filepath.Join(base, "outside")}
	for _, dir := range []string{fx.project, fx.outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fx.inURL, fx.outURL = fileTabURL(filepath.Join(fx.project, "page.html")), fileTabURL(filepath.Join(fx.outside, "page.html"))
	boundary := tools.NewReadBoundary([]string{fx.project}, nil, tools.CredentialSources{})
	fx.ctx = tools.WithExecutionContext(tools.WithReadBoundary(context.Background(), boundary),
		tools.ExecutionContext{OperationID: seam.OpaqueID("op-1")})
	return fx
}

func dispatchAction(ctx context.Context, f *Family, action string) (tools.ToolResult, error) {
	raw, _ := json.Marshal(map[string]any{"action": action})
	return f.Dispatch(ctx, tools.ToolCall{ID: "c", Name: "browser", Arguments: raw})
}

// activeTab is a tab list whose active tab is not the document being read.
func activeTab(url string) func() TabList {
	return func() TabList { return TabList{ActiveTabID: "t9", Tabs: []TabInfo{{ID: "t9", URL: url, Active: true}}} }
}

// In Project mode the read follows the document the action is bound to, never
// whichever tab happens to be active; a page that moves outside while it is
// read is withheld; a page that cannot be named is refused.
func TestProjectPageReadFollowsTheBoundDocumentNotTheActiveTab(t *testing.T) {
	fx := newFileTabFixture(t)
	read := func(ctx context.Context, bound, next, active string, named bool) (tools.ToolResult, error) {
		current := bound
		f := &Family{DOM: documentDOM{fixedSnapshotDOM: fixedSnapshotDOM{text: "PAGE TEXT"}, bound: &current, next: next},
			ListTabs: activeTab(active), Snapshots: readsnap.New(readsnap.Options{})}
		if named {
			f.DocumentURL = func(context.Context) (string, error) { return current, nil }
		}
		return dispatchAction(ctx, f, "read_page")
	}

	// The bound document is outside; the active tab is a harmless web page.
	if _, err := read(fx.ctx, fx.outURL, "", "https://example.test/", true); err == nil ||
		!strings.Contains(err.Error(), "this tab shows a local file") || !strings.Contains(err.Error(), "is outside them") {
		t.Fatalf("read of a bound file document outside: err=%v", err)
	}
	// The bound document is inside; an active tab outside does not decide it.
	for _, served := range []string{fx.inURL, "https://example.test/"} {
		result, err := read(fx.ctx, served, "", fx.outURL, true)
		if err != nil || result.IsError || !strings.Contains(string(result.Blocks[0].Data), "PAGE TEXT") {
			t.Fatalf("read of %s: result=%+v err=%v", served, result, err)
		}
	}
	// Moved outside while read: refused before the walk is stored or returned.
	if result, err := read(fx.ctx, fx.inURL, fx.outURL, "https://example.test/", true); !refusedOutside(result, err) ||
		strings.Contains(result.Content, "PAGE TEXT") {
		t.Fatalf("a page that moved outside while read was returned: %+v err=%v", result, err)
	}
	// No way to name the bound document: refused in Project mode.
	if _, err := read(fx.ctx, fx.inURL, "", fx.inURL, false); err == nil ||
		!strings.Contains(err.Error(), "cannot name the document") {
		t.Fatalf("read with no document port: err=%v", err)
	}
	// Full and Plan carry no boundary and are untouched.
	if result, err := read(context.Background(), fx.outURL, "", fx.outURL, false); err != nil || result.IsError {
		t.Fatalf("read with no boundary: result=%+v err=%v", result, err)
	}
}

// The URL the walk itself reports is the document actually read: one outside
// the boundary is refused and never stored, even when the bound browser named
// an inside page a moment before.
func TestProjectPageReadRefusesAWalkOfAnOutsideDocumentBeforeStoringIt(t *testing.T) {
	fx := newFileTabFixture(t)
	store := readsnap.New(readsnap.Options{})
	bound, walked := fx.inURL, fx.outURL
	f := &Family{DOM: documentDOM{fixedSnapshotDOM: fixedSnapshotDOM{text: "PAGE TEXT"}, bound: &bound, walked: &walked},
		DocumentURL: func(context.Context) (string, error) { return bound, nil }, Snapshots: store}
	result, err := dispatchAction(fx.ctx, f, "read_page")
	if err == nil || !strings.Contains(err.Error(), "is outside them") || strings.Contains(result.Content, "PAGE TEXT") {
		t.Fatalf("walk of an outside document: result=%+v err=%v", result, err)
	}

	// A snapshot taken where no boundary applied is not served page by page
	// in Project mode when it holds an outside file.
	full := &Family{DOM: documentDOM{fixedSnapshotDOM: fixedSnapshotDOM{text: strings.Repeat("x", 300)}, bound: &walked},
		Snapshots: store}
	raw, _ := json.Marshal(map[string]any{"action": "read_page", "limit": 100})
	first, err := full.Dispatch(context.Background(), tools.ToolCall{ID: "c", Arguments: raw})
	if err != nil {
		t.Fatal(err)
	}
	var payload map[string]any
	if err := json.Unmarshal(first.Blocks[0].Data, &payload); err != nil {
		t.Fatal(err)
	}
	cursor, _ := payload["next_cursor"].(string)
	if cursor == "" {
		t.Fatalf("no cursor: %v", payload)
	}
	full.DocumentURL = func(context.Context) (string, error) { return "https://example.test/", nil }
	raw, _ = json.Marshal(map[string]any{"action": "read_page", "cursor": cursor})
	if _, err := full.Dispatch(fx.ctx, tools.ToolCall{ID: "c", Arguments: raw}); err == nil || !strings.Contains(err.Error(), "is outside them") {
		t.Fatalf("cursor page of an outside snapshot in Project mode: err=%v", err)
	}
}

// documentCaptureHost captures a picture and, while it does, moves the bound
// document to next.
type documentCaptureHost struct {
	measuredInputHost
	bound *string
	next  string
}

func (h documentCaptureHost) Capture(context.Context) (capture.Result, error) {
	if h.next != "" {
		*h.bound = h.next
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		return capture.Result{}, err
	}
	return capture.Result{PNG: buf.Bytes(), Width: 2, Height: 2}, nil
}

// A screenshot of a bound document that moved outside during the capture is
// refused before the picture is published as an object.
func TestProjectScreenshotOfADocumentThatMovedOutsideIsNeverPublished(t *testing.T) {
	fx := newFileTabFixture(t)
	shot := func(next string) (tools.ToolResult, error, int) {
		root := filepath.Join(t.TempDir(), "objects")
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		bound := fx.inURL
		f := &Family{Host: documentCaptureHost{bound: &bound, next: next}, Objects: &objects.Store{Root: root},
			DOM: fixedSnapshotDOM{}, DocumentURL: func(context.Context) (string, error) { return bound, nil },
			ListTabs: activeTab("https://example.test/")}
		result, err := dispatchAction(fx.ctx, f, "screenshot")
		published := 0
		_ = filepath.WalkDir(root, func(_ string, entry os.DirEntry, _ error) error {
			if entry != nil && !entry.IsDir() {
				published++
			}
			return nil
		})
		return result, err, published
	}
	if result, err, published := shot(""); err != nil || result.IsError || published != 1 {
		t.Fatalf("screenshot of an inside document: result=%+v err=%v published=%d", result, err, published)
	}
	result, err, published := shot(fx.outURL)
	if published != 0 {
		t.Fatalf("a picture of an outside document was published (%d objects): result=%+v err=%v", published, result, err)
	}
	if !refusedOutside(result, err) {
		t.Fatalf("screenshot of a document that moved outside: result=%+v err=%v", result, err)
	}
}

// refusedOutside reports a boundary refusal, as an error or as a result whose
// content was withheld by the final check.
func refusedOutside(result tools.ToolResult, err error) bool {
	if err != nil {
		return strings.Contains(err.Error(), "is outside them")
	}
	return result.IsError && strings.Contains(result.Content, "is outside them")
}
