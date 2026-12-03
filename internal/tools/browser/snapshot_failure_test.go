package browser

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/browser/dom"
)

// failingPageDOM fails every fresh read_page walk with err.
type failingPageDOM struct {
	fixedSnapshotDOM
	err error
}

func (d failingPageDOM) ExtractPage(context.Context, dom.ExtractRequest) (string, dom.Extraction, error) {
	return "", dom.Extraction{}, d.err
}

// gormlin_bugs:586 (b): a fresh read_page has no cursor, so its untyped
// failure names the native cause and a next step that can work.
func TestFreshReadPageFailureNamesCause(t *testing.T) {
	count := captureLogs(t)
	f := &Family{DOM: failingPageDOM{err: nativeRefusal{"unavailable", "renderer_bridge_refused"}}}
	_, err := readPageCall(t, f, map[string]any{"action": "read_page"})
	if err == nil {
		t.Fatal("failed walk succeeded")
	}
	if strings.Contains(err.Error(), "cursor") {
		t.Errorf("fresh read refusal carries a cursor hint: %q", err.Error())
	}
	for _, want := range []string{"read_error_code=unavailable", "stage=extract", "renderer_bridge_refused", "selector"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("refusal %q lacks %q", err.Error(), want)
		}
	}
	if n := count("ERROR", "browser read failed"); n != 1 {
		t.Fatalf("logged ERROR browser read failed=%d, want 1", n)
	}
}

// gormlin_bugs:586 (c): when the caller's own deadline ends the read, the
// bridge did not break: INFO, never an ERROR about it.
func TestCallerDeadlineReadIsInfo(t *testing.T) {
	ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	for _, action := range []string{"read_page", accessibilityKind} {
		count := captureLogs(t)
		err := snapshotReadError(ctx, action, action, "extract", &ReadStageError{Stage: "computed_tree", Err: nativeTimeout{}})
		if err.Code == CodeAXUnavailable || err.Code == CodeTimeBudget || !strings.Contains(err.Error(), "own deadline") ||
			strings.Contains(err.Error(), "cursor") {
			t.Errorf("%s: refusal %q", action, err.Error())
		}
		if i, w, e := count("INFO", "browser read stopped by its caller"), count("WARN", ""), count("ERROR", ""); i != 1 || w != 0 || e != 0 {
			t.Errorf("%s: logged INFO=%d WARN=%d ERROR=%d, want 1, 0, 0", action, i, w, e)
		}
	}
}
