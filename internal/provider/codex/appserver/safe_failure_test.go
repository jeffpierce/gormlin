package appserver

import (
	"errors"
	"os"
	"strings"
	"syscall"
	"testing"
)

func TestClassifyFailureKeepsSafeErrnoAndCleanupCause(t *testing.T) {
	err := errors.Join(
		&os.PathError{Op: "fork/exec", Path: "C:/secret/codex.exe", Err: syscall.ENOENT},
		&CleanupUncertainError{cause: "job_handle_missing"},
	)
	details := ClassifyFailure(err)
	joined := strings.Join(details.CauseChain, ",")
	if details.Cause != "process_cleanup_unconfirmed" || details.ProviderStatus != "errno:2" ||
		!strings.Contains(joined, "cleanup:job_handle_missing") || !strings.Contains(joined, "errno:2") {
		t.Fatalf("failure details lost actual causes: %+v", details)
	}
	if strings.Contains(joined, "secret") || strings.Contains(joined, "codex.exe") {
		t.Fatalf("failure details exposed a path: %+v", details)
	}
}
