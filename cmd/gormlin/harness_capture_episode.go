package main

import (
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/browser/capture"
	"github.com/jeffpierce/gormlin/internal/diag"
)

const captureWarningAfter = 3
const captureWarningAge = 30 * time.Second

var harnessCaptureEpisode struct {
	sync.Mutex
	cause  string
	first  time.Time
	tries  int
	warned bool
}

func reportHarnessCaptureFailure(log *slog.Logger, message, cause string, attrs ...any) {
	now := time.Now()
	harnessCaptureEpisode.Lock()
	if harnessCaptureEpisode.cause != cause {
		harnessCaptureEpisode.cause = cause
		harnessCaptureEpisode.first = now
		harnessCaptureEpisode.tries = 0
		harnessCaptureEpisode.warned = false
	}
	harnessCaptureEpisode.tries++
	tries, age := harnessCaptureEpisode.tries, now.Sub(harnessCaptureEpisode.first)
	emitWarn := !harnessCaptureEpisode.warned && (tries >= captureWarningAfter || age >= captureWarningAge)
	if emitWarn {
		harnessCaptureEpisode.warned = true
	}
	harnessCaptureEpisode.Unlock()
	attrs = append(attrs, "module", "shell", "receipt", true, "effect", "capture failed; retry the screenshot; if it keeps failing, inspect the browser capture worker",
		"consecutive_attempts", tries, "outage_ms", age.Milliseconds())
	if emitWarn {
		log.Warn(message+"; screenshot retries are still failing", attrs...)
	} else {
		log.Debug(message, attrs...)
	}
}

func reportHarnessCaptureSuccess(log *slog.Logger, feature, callID string) {
	harnessCaptureEpisode.Lock()
	cause, first, tries, warned := harnessCaptureEpisode.cause, harnessCaptureEpisode.first, harnessCaptureEpisode.tries, harnessCaptureEpisode.warned
	harnessCaptureEpisode.cause = ""
	harnessCaptureEpisode.first = time.Time{}
	harnessCaptureEpisode.tries = 0
	harnessCaptureEpisode.warned = false
	harnessCaptureEpisode.Unlock()
	if warned {
		log.Info("harness screenshot capture recovered", "module", "shell", "receipt", true, "recovered", true,
			"feature", feature, "tool_call_id", callID, "prior_cause", cause, "failed_attempts", tries,
			"outage_ms", time.Since(first).Milliseconds())
	}
}

func harnessCaptureWorkerAttrs(err error) []any {
	var worker *capture.Error
	if !errors.As(err, &worker) || worker == nil || worker.Stage != "decode_response" {
		return nil
	}
	attrs := make([]any, 0, 4)
	processError, _ := diag.RedactText(worker.ProcessError)
	attrs = append(attrs, "process_error", processError)
	stderr, _ := diag.RedactText(worker.WorkerStderrTail)
	if len(stderr) > 2048 {
		start := len(stderr) - 2048
		for start < len(stderr) && !utf8.RuneStart(stderr[start]) {
			start++
		}
		stderr = stderr[start:]
	}
	attrs = append(attrs, "worker_stderr_tail", strings.TrimSpace(stderr))
	return attrs
}
