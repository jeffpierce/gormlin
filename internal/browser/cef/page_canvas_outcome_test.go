//go:build windows || darwin || linux

package cef

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// Shim outcome 5 (PROBE_ABANDONED, shim_page_canvas.c) means the page's DevTools
// agent went away while its close was already asked: the probe ended with the
// page. A probe that fails on a live page (outcome 4) still warns.
func TestPageCanvasProbeOutcomeLevels(t *testing.T) {
	var logs bytes.Buffer
	host := &Host{log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	setActiveHost(host)
	t.Cleanup(func() { clearActiveHost(host) })

	goCefPageCanvas(9, 9, 3, 4, 5, 0, 0, 0, nil) // RENDERER_PROBE, WEB_PENDING, PROBE_ABANDONED
	if !strings.Contains(logs.String(), `msg=cef.page_canvas.probe_abandoned`) {
		t.Fatalf("an abandoned probe on a closing page was not recorded as its own receipt: %s", logs.String())
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("a probe abandoned with a closing page was a warning: %s", logs.String())
	}

	logs.Reset()
	goCefPageCanvas(9, 9, 3, 4, 4, 0, 0, 0, nil) // PROBE_FAILED
	if !strings.Contains(logs.String(), `level=WARN msg=cef.page_canvas.paint_probe_failed`) {
		t.Fatalf("a probe failure on a live page stopped warning: %s", logs.String())
	}
}
