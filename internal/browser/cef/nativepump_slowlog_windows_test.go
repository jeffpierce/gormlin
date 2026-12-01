//go:build windows

package cef

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestNativePumpStallTimingDoesNotWarn(t *testing.T) {
	old := starvationBoot
	starvationBoot = time.Now().Add(-starvationStartupGrace - time.Second)
	t.Cleanup(func() { starvationBoot = old })
	var out bytes.Buffer
	p := &nativePump{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	op := &nativeOperation{stage: "test"}
	p.logSlow("cef.native.stalled", op, nativeSlowThreshold+time.Second)
	line := out.String()
	if !strings.Contains(line, "level=INFO") || !strings.Contains(line, "cef.native.stalled") || strings.Contains(line, "level=WARN") {
		t.Fatalf("native pump timing level: %s", line)
	}
}
