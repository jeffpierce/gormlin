package main

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/browser/capture"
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

func TestHarnessCaptureStderrTailKeepsUTF8Boundary(t *testing.T) {
	workerErr := &capture.Error{Code: "worker_protocol", Stage: "decode_response", WorkerStderrTail: strings.Repeat("a", 2047) + "é"}
	attrs := harnessCaptureWorkerAttrs(workerErr)
	got := attrs[len(attrs)-1].(string)
	if !utf8.ValidString(got) || !strings.HasSuffix(got, "é") {
		t.Fatalf("stderr tail cut a UTF-8 rune: %q valid=%v", got, utf8.ValidString(got))
	}
}

func TestHarnessCaptureEpisodeCarriesWorkerExitAndStderr(t *testing.T) {
	harnessCaptureEpisode.Lock()
	harnessCaptureEpisode.cause, harnessCaptureEpisode.first, harnessCaptureEpisode.tries, harnessCaptureEpisode.warned = "", time.Time{}, 0, false
	harnessCaptureEpisode.Unlock()
	var out bytes.Buffer
	log := slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	workerErr := &capture.Error{Code: "worker_protocol", Stage: "decode_response", ProcessError: "exit status 1", WorkerStderrTail: "native capture worker crashed"}
	attrs := harnessCaptureWorkerAttrs(workerErr)
	for i := 0; i < captureWarningAfter; i++ {
		reportHarnessCaptureFailure(log, "harness screenshot failed", "worker_protocol:decode_response", attrs...)
	}
	for _, want := range []string{"level=DEBUG", "level=WARN", "process_error=\"exit status 1\"", "worker_stderr_tail=\"native capture worker crashed\""} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("episode record missing %q: %s", want, out.String())
		}
	}
}
