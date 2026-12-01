package cef

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestPumpStarvationTimingDoesNotWarn(t *testing.T) {
	old := starvationBoot
	starvationBoot = time.Now().Add(-starvationStartupGrace - time.Second)
	t.Cleanup(func() { starvationBoot = old })
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	var tracker starvationTracker
	tracker.lag(log, starvationThreshold+time.Second, false, []any{"module", moduleBrowser})
	line := out.String()
	if !strings.Contains(line, "level=INFO") || !strings.Contains(line, "cef.pump.starvation") || strings.Contains(line, "level=WARN") {
		t.Fatalf("pump timing level: %s", line)
	}
}
