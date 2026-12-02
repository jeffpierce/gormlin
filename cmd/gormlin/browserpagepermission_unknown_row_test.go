package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/bridge"
	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// An unknown callback must never read "Not granted": an answer may have been in
// flight. This drives the real projection (BrowserControl state route) for both
// ways a callback becomes unknown, then renders the wire row with the real page
// component (bug gormlin_bugs:519).
func TestUnknownPermissionCallbackRowNeverReadsNotGranted(t *testing.T) {
	const neutral = "Answer not confirmed. Ask again if you still want it."
	cases := []struct {
		name  string
		drive func(b *browserWiring, op *pagePermissionOperation)
	}{
		{"effect context retired while held", func(b *browserWiring, op *pagePermissionOperation) {
			b.observePagePermissionEffectRetired(7, "test_retired")
		}},
		{"answer sent then effect context retired", func(b *browserWiring, op *pagePermissionOperation) {
			b.observePagePermissionEffectRetired(7, "test_retired")
			b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackUnknown}, nil)
		}},
		{"shadow confirmed but delivery unknown", func(b *browserWiring, op *pagePermissionOperation) {
			b.finishPagePermissionAnswer(op, cef.PagePermissionAnswerObservation{Callback: cef.PagePermissionCallbackUnknown, ShadowConfirmed: true}, nil)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var logs bytes.Buffer
			b := newBrowserWiring(Gate{}, nil, slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
			op := &pagePermissionOperation{
				base: pendingPagePrompt{requestID: 7, prompt: bridge.BrowserPagePermission{
					ID: "7", Origin: "https://example.test", Permissions: []string{"geolocation"}, ContentRevision: 1}},
				callback: cef.PagePermissionCallbackHeld, visible: true,
			}
			b.pageAccess.operations = map[uint64]*pagePermissionOperation{7: op}
			tc.drive(b, op)
			b.projectPagePermissionOperations()
			result, err := b.BrowserControl(context.Background(), bridge.BrowserControlEvent{Action: bridge.BrowserActionState})
			if err != nil {
				t.Fatal(err)
			}
			if len(result.PagePermissions) != 1 {
				t.Fatalf("browser state route returned %d rows, want one", len(result.PagePermissions))
			}
			row := result.PagePermissions[0]
			if row.CallbackState != string(cef.PagePermissionCallbackUnknown) || row.RecoveryDetail != neutral {
				t.Fatalf("unknown callback row = callback %q detail %q, want unknown/%q", row.CallbackState, row.RecoveryDetail, neutral)
			}
			if got := renderPermissionRowsWithPage(t, row); got != "example.test "+neutral {
				t.Fatalf("page row text = %q, want %q", got, "example.test "+neutral)
			}
		})
	}
}

// renderPermissionRowsWithPage runs frontend/tests/render-page-permission-rows.mjs
// on the wire row. It skips (loudly) when node or frontend/node_modules is absent.
func renderPermissionRowsWithPage(t *testing.T, row bridge.BrowserPagePermission) string {
	t.Helper()
	node, err := exec.LookPath("node")
	frontend := filepath.Join("..", "..", "frontend")
	if err != nil {
		t.Skipf("page render step not run: node not found: %v", err)
	}
	if _, err := os.Stat(filepath.Join(frontend, "node_modules")); err != nil {
		t.Skipf("page render step not run: frontend/node_modules missing: %v", err)
	}
	in, err := json.Marshal([]bridge.BrowserPagePermission{row})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, filepath.Join("tests", "render-page-permission-rows.mjs"))
	cmd.Dir = frontend
	cmd.Stdin = bytes.NewReader(in)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("render page row: %v: %s", err, strings.TrimSpace(errb.String()))
	}
	var texts []string
	if err := json.Unmarshal(out.Bytes(), &texts); err != nil || len(texts) != 1 {
		t.Fatalf("render page row output %q: %v", out.String(), err)
	}
	return texts[0]
}
