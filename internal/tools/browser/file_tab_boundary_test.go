package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// showing names *url as the browser process would, whatever it is by then.
func showing(url *string) DocumentReader {
	return func(context.Context) (DocumentIdentity, error) {
		return DocumentIdentity{URL: *url, Document: *url, ObservedAt: time.Now()}, nil
	}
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
			f.Document = showing(&current)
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
		Document: showing(&bound), Snapshots: store}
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
	web := "https://example.test/"
	full.Document = showing(&web)
	raw, _ = json.Marshal(map[string]any{"action": "read_page", "cursor": cursor})
	if _, err := full.Dispatch(fx.ctx, tools.ToolCall{ID: "c", Arguments: raw}); err == nil || !strings.Contains(err.Error(), "is outside them") {
		t.Fatalf("cursor page of an outside snapshot in Project mode: err=%v", err)
	}
}

// documentCaptureHost captures a picture. While it does, the page can move
// the bound document's URL to next, or replace the document behind a URL that
// has not caught up yet (document set), the way a navigation can outrun the
// URL the host keeps.
type documentCaptureHost struct {
	measuredInputHost
	bound    *string
	next     string
	document *int
	replace  bool
}

func (h documentCaptureHost) Capture(context.Context) (capture.Result, error) {
	if h.next != "" {
		*h.bound = h.next
	}
	if h.replace {
		*h.document++
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		return capture.Result{}, err
	}
	return capture.Result{PNG: buf.Bytes(), Width: 2, Height: 2}, nil
}

type shotCase struct {
	start, next string // the bound document's URL, and where the capture moves it
	replace     bool   // the capture replaces the document behind the URL
	frameURL    string // the URL the page itself reports, when it differs from the host's
	unnamed     bool   // the browser cannot name the captured document
	frames      []string
	replaced    string // a file a frame stopped showing, replacedAgo before each look
	replacedAgo time.Duration
}

func takeShot(t *testing.T, ctx context.Context, c shotCase) (tools.ToolResult, error, int) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "objects")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	bound, document := c.start, 1
	f := &Family{Host: documentCaptureHost{bound: &bound, next: c.next, document: &document, replace: c.replace},
		Objects: &objects.Store{Root: root}, DOM: fixedSnapshotDOM{},
		ListTabs: activeTab("https://example.test/")}
	if !c.unnamed {
		f.Document = func(context.Context) (DocumentIdentity, error) {
			url := bound
			if c.frameURL != "" {
				url = c.frameURL
			}
			shown := DocumentIdentity{URL: url, Document: fmt.Sprint(document), Files: c.frames, ObservedAt: time.Now()}
			if c.replaced != "" {
				shown.Replaced = []ReplacedFile{{URL: c.replaced, At: time.Now().Add(-c.replacedAgo)}}
			}
			return shown, nil
		}
	}
	result, err := dispatchAction(ctx, f, "screenshot")
	published := 0
	_ = filepath.WalkDir(root, func(_ string, entry os.DirEntry, _ error) error {
		if entry != nil && !entry.IsDir() {
			published++
		}
		return nil
	})
	return result, err, published
}

// A screenshot of a bound document that moved outside during the capture is
// refused before the picture is published as an object.
func TestProjectScreenshotOfADocumentThatMovedOutsideIsNeverPublished(t *testing.T) {
	fx := newFileTabFixture(t)
	if result, err, published := takeShot(t, fx.ctx, shotCase{start: fx.inURL}); err != nil || result.IsError || published != 1 {
		t.Fatalf("screenshot of an inside document: result=%+v err=%v published=%d", result, err, published)
	}
	result, err, published := takeShot(t, fx.ctx, shotCase{start: fx.inURL, next: fx.outURL})
	if published != 0 {
		t.Fatalf("a picture of an outside document was published (%d objects): result=%+v err=%v", published, result, err)
	}
	if err == nil {
		t.Fatalf("screenshot of a document that moved outside: result=%+v", result)
	}
}

// The picture is tied to the document the page itself reports around the
// capture, not to the URL the host keeps for the tab: a new document that
// replaced the page while it was captured is refused even when the host's URL
// has not caught up, and so is a document the page reports as an outside file
// while the host still names an inside one. A page that cannot name its
// document is refused in Project mode.
func TestProjectScreenshotIsTiedToTheCapturedDocument(t *testing.T) {
	fx := newFileTabFixture(t)
	for name, c := range map[string]shotCase{
		"replaced while captured, URL not caught up": {start: fx.inURL, replace: true},
		"ordinary page replaced while captured":      {start: "https://example.test/a", replace: true},
		"the page reports an outside file":           {start: fx.inURL, frameURL: fx.outURL},
		"the document cannot be named":               {start: fx.inURL, unnamed: true},
		"an iframe shows an outside file":            {start: fx.inURL, frames: []string{fx.inURL, fx.outURL}},
		"an outside file could still be on screen":   {start: fx.inURL, replaced: fx.outURL, replacedAgo: time.Second},
	} {
		result, err, published := takeShot(t, fx.ctx, c)
		if published != 0 || err == nil {
			t.Fatalf("%s: published=%d result=%+v err=%v", name, published, result, err)
		}
		if strings.Contains(name, "replaced") && !strings.Contains(err.Error(), "changed to another document while it was being captured") {
			t.Fatalf("%s: err=%v", name, err)
		}
	}
}

// Ordinary web pages keep their screenshots in Project mode, and Full mode is
// untouched: no boundary, no document reads.
func TestProjectScreenshotsOfOrdinaryPagesAreKept(t *testing.T) {
	fx := newFileTabFixture(t)
	for _, url := range []string{"https://example.test/", "http://example.test/page", fx.inURL} {
		if result, err, published := takeShot(t, fx.ctx, shotCase{start: url, frames: []string{fx.inURL},
			replaced: fx.outURL, replacedAgo: 2 * replacedPixels}); err != nil || result.IsError || published != 1 {
			t.Fatalf("screenshot of %s in Project mode: result=%+v err=%v published=%d", url, result, err, published)
		}
	}
	full := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: seam.OpaqueID("op-2")})
	if result, err, published := takeShot(t, full, shotCase{start: fx.outURL, replace: true, unnamed: true}); err != nil || result.IsError || published != 1 {
		t.Fatalf("screenshot with no boundary: result=%+v err=%v published=%d", result, err, published)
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

// A Project-mode action puts its boundary on the page it drives: a file the
// page then opens is refused, the refusal names the path and the way out, and
// the run hears of it once, at the action when it is in time and otherwise at
// its next call. Another run never hears of it; Full mode takes the gate off.
func TestProjectActionGatesTheFilesItsPageOpens(t *testing.T) {
	fx := newFileTabFixture(t)
	url := fx.inURL
	var gate func(string) error
	f := &Family{DOM: documentDOM{fixedSnapshotDOM: fixedSnapshotDOM{text: "PAGE TEXT"}, bound: &url}, Document: showing(&url),
		Snapshots:           readsnap.New(readsnap.Options{}),
		GuardFileNavigation: func(_ context.Context, next func(string) error) { gate = next },
		AdmitMutation:       func(ctx context.Context, _ string) (context.Context, error) { return ctx, nil }}
	onNavigate := func() {}
	f.Navigation = func(context.Context, string, string) seam.BrowserNavigationReceipt {
		onNavigate()
		return seam.BrowserNavigationReceipt{Outcome: "issued"}
	}
	if result, err := dispatchAction(fx.ctx, f, "reload"); err != nil || result.IsError || gate == nil {
		t.Fatalf("action with nothing stopped: result=%+v err=%v gated=%t", result, err, gate != nil)
	}
	for _, allowed := range []string{fx.inURL, fx.inURL + "#part", "https://example.test/"} {
		if err := gate(allowed); err != nil {
			t.Fatalf("gate refused %s: %v", allowed, err)
		}
	}
	// Too late for the action that caused it: the next call reports it, once.
	err := gate(fx.outURL)
	if err == nil || !strings.Contains(err.Error(), "page.html") || !strings.Contains(err.Error(), tools.ReadRuleBoundary) ||
		!strings.Contains(err.Error(), "ask the operator") {
		t.Fatalf("gate on an outside file: %v", err)
	}
	other := tools.WithExecutionContext(fx.ctx, tools.ExecutionContext{OperationID: "op-other"})
	if _, err := dispatchAction(other, f, "read_page"); err != nil {
		t.Fatalf("another run heard of the stopped file: %v", err)
	}
	if _, err := dispatchAction(fx.ctx, f, "read_page"); err == nil || !strings.Contains(err.Error(), "tried to open a local file") {
		t.Fatalf("next call did not report the stopped file: %v", err)
	}
	if _, err := dispatchAction(fx.ctx, f, "read_page"); err != nil {
		t.Fatalf("the stopped file was reported twice: %v", err)
	}
	// In time: the action itself reports it.
	onNavigate = func() { _ = gate(fx.outURL) }
	if _, err := dispatchAction(fx.ctx, f, "reload"); err == nil || !strings.Contains(err.Error(), "tried to open a local file") {
		t.Fatalf("action whose page opened an outside file: %v", err)
	}
	onNavigate = func() {}
	full := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1"})
	if _, err := dispatchAction(full, f, "reload"); err != nil || gate != nil {
		t.Fatalf("Full mode kept the gate: gated=%t err=%v", gate != nil, err)
	}
}
