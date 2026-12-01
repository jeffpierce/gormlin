package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
)

func TestHarnessCaptureLogsOnlyPersistentFailureAsWarning(t *testing.T) {
	harnessCaptureEpisode.Lock()
	harnessCaptureEpisode.cause, harnessCaptureEpisode.first, harnessCaptureEpisode.tries, harnessCaptureEpisode.warned = "", time.Time{}, 0, false
	harnessCaptureEpisode.Unlock()
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	for i := 0; i < captureWarningAfter-1; i++ {
		reportHarnessCaptureFailure(log, "harness screenshot failed", "worker_protocol:decode_response")
	}
	if strings.Contains(out.String(), "level=WARN") || strings.Count(out.String(), "level=DEBUG") != 2 {
		t.Fatalf("transient failures reached WARN: %s", out.String())
	}
	reportHarnessCaptureFailure(log, "harness screenshot failed", "worker_protocol:decode_response")
	if strings.Count(out.String(), "level=WARN") != 1 {
		t.Fatalf("persistent failure warning count: %s", out.String())
	}
	reportHarnessCaptureFailure(log, "harness screenshot failed", "worker_protocol:decode_response")
	if strings.Count(out.String(), "level=WARN") != 1 {
		t.Fatalf("persistent failure repeated WARN: %s", out.String())
	}
	reportHarnessCaptureSuccess(log, "harness_screenshot", "call")
	if !strings.Contains(out.String(), "harness screenshot capture recovered") || !strings.Contains(out.String(), "level=INFO") {
		t.Fatalf("recovery receipt missing: %s", out.String())
	}
}
