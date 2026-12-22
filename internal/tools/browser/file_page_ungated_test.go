package browser

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A page in the project that this run's gate did not open (the person opened
// it, or it loaded after another run ended) passes the check by its path while
// the screen can show other bytes: reading or picturing it is refused, the
// refusal says to open it in a new tab, and nothing touches the tab. The same
// page opened by this run is read, and web pages are not held to it.
func TestProjectReadRefusesALocalPageThisRunDidNotOpen(t *testing.T) {
	fx := newFileTabFixture(t)
	if err := os.WriteFile(filepath.Join(fx.project, "page.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	refused := func(name string, err error) {
		t.Helper()
		if err == nil {
			t.Fatalf("%s was served", name)
		}
		for _, want := range []string{"page.html", "was not opened by this run", "new_tab", pageOutsideGate, "The tab was left as it is"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("%s: the refusal does not say %q: %v", name, want, err)
			}
		}
	}
	run, url := "", fx.inURL
	page := &Family{DOM: documentDOM{fixedSnapshotDOM: fixedSnapshotDOM{text: strings.Repeat("PAGE TEXT ", 50)}, bound: &url},
		Snapshots: readsnap.New(readsnap.Options{}),
		Document: func(context.Context) (DocumentIdentity, error) {
			return DocumentIdentity{URL: url, Document: "1", FileRun: run, ObservedAt: time.Now()}, nil
		}}
	for _, action := range []string{"read_page", "read_accessibility_tree", "audit_accessibility", "measure_contrast", "evaluate"} {
		for _, other := range []string{"", "op-earlier"} {
			run = other
			_, err := dispatchAction(fx.ctx, page, action)
			refused(action+" of a page opened by "+other, err)
		}
	}
	run = "op-1"
	raw, _ := json.Marshal(map[string]any{"action": "read_page", "limit": 100})
	first, err := page.Dispatch(fx.ctx, tools.ToolCall{ID: "c", Arguments: raw})
	if err != nil || first.IsError {
		t.Fatalf("read of a page this run opened: %+v %v", first, err)
	}
	// Its stored read is this run's too; a later run is not served from it.
	var payload map[string]any
	if err := json.Unmarshal(first.Blocks[0].Data, &payload); err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(map[string]any{"action": "read_page", "cursor": payload["next_cursor"], "limit": 100})
	if again, err := page.Dispatch(fx.ctx, tools.ToolCall{ID: "c", Arguments: raw}); err != nil || again.IsError {
		t.Fatalf("next part of this run's read: %+v %v", again, err)
	}
	later := tools.WithExecutionContext(fx.ctx, tools.ExecutionContext{OperationID: "op-later"})
	run = "op-later"
	_, err = page.Dispatch(later, tools.ToolCall{ID: "c", Arguments: raw})
	refused("an earlier run's stored read", err)
	run, url = "", "https://example.test/"
	if result, err := dispatchAction(fx.ctx, page, "read_page"); err != nil || result.IsError {
		t.Fatalf("read of a web page: %+v %v", result, err)
	}

	for name, c := range map[string]shotCase{
		"page":     {start: fx.inURL, fileRun: "op-earlier"},
		"replaced": {start: "https://example.test/", replaced: fx.inURL, replacedAgo: time.Second, replacedRun: "op-earlier"},
	} {
		_, err, published := takeShot(t, fx.ctx, c)
		if err == nil || published != 0 || !strings.Contains(err.Error(), "was not opened by this run") {
			t.Fatalf("screenshot of a %s another run opened: published=%d err=%v", name, published, err)
		}
	}
}
