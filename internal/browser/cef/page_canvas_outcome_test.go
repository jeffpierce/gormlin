//go:build windows || darwin || linux

package cef

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func TestPageCanvasProbeOutcomeLevels(t *testing.T) {
	var logs bytes.Buffer
	host := &Host{log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	setActiveHost(host)
	t.Cleanup(func() { clearActiveHost(host) })

	goCefPageCanvas(9, 9, 3, 4, 5, 0, 0, 0, nil, 0, nil, 0)
	if !strings.Contains(logs.String(), "level=DEBUG msg=cef.page_canvas.probe_abandoned") {
		t.Fatalf("a page close was not kept at DEBUG: %s", logs.String())
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("a closed page probe was a warning: %s", logs.String())
	}

	logs.Reset()
	goCefPageCanvas(9, 9, 3, 4, 7, 0, 0, 0, nil, 0, nil, 0)
	if !strings.Contains(logs.String(), "level=WARN msg=cef.page_canvas.probe_timeout") {
		t.Fatalf("a live page timeout did not warn as its own outcome: %s", logs.String())
	}
}
