package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/browser/readsnap"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// A Project-mode action puts its boundary on the page it drives: a file the
// page then opens is refused, the refusal names the path and the way out, and
// the run hears of it once, at the action when it is in time and otherwise at
// its next call. Another run never hears of it; Full mode takes the gate off.
func TestProjectActionGatesTheFilesItsPageOpens(t *testing.T) {
	fx := newFileTabFixture(t)
	url := fx.inURL
	if err := os.WriteFile(filepath.Join(fx.project, "page.html"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	var gate func(string, bool) error
	guard := func(_ context.Context, next func(string, bool) (*localfile.Opened, error)) {
		if gate = nil; next != nil {
			gate = func(url string, resource bool) error {
				file, err := next(url, resource)
				if (file != nil) != (err == nil && strings.HasPrefix(url, "file:")) {
					t.Fatalf("%s: file=%t err=%v", url, file != nil, err)
				}
				if file != nil {
					file.Close()
				}
				return err
			}
		}
	}
	f := &Family{DOM: documentDOM{fixedSnapshotDOM: fixedSnapshotDOM{text: "PAGE TEXT"}, bound: &url}, Document: showing(&url),
		Snapshots:           readsnap.New(readsnap.Options{}),
		GuardFileNavigation: guard,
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
		if err := gate(allowed, false); err != nil {
			t.Fatalf("gate refused %s: %v", allowed, err)
		}
	}
	// A page may miss an outside image without its action failing.
	if err := gate(fx.outURL, true); err == nil {
		t.Fatal("the gate let an outside image load")
	}
	if _, err := dispatchAction(fx.ctx, f, "read_page"); err != nil {
		t.Fatalf("a missing image failed the next call: %v", err)
	}
	// Too late for the action that caused it: the next call reports it, once.
	err := gate(fx.outURL, false)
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
	onNavigate = func() { _ = gate(fx.outURL, false) }
	if _, err := dispatchAction(fx.ctx, f, "reload"); err == nil || !strings.Contains(err.Error(), "tried to open a local file") {
		t.Fatalf("action whose page opened an outside file: %v", err)
	}
	onNavigate = func() {}
	full := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-1"})
	if _, err := dispatchAction(full, f, "reload"); err != nil || gate != nil {
		t.Fatalf("Full mode kept the gate: gated=%t err=%v", gate != nil, err)
	}
}
