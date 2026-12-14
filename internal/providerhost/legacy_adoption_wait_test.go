package providerhost

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/providerconfig"
)

// Legacy adoption retries until every ref is adopted, so at --log-level error
// each failed ref is an INFO with its cause every pass (a repeat too), the
// failing wait writes one WARN however its cause changes, and the pass with
// no failure writes the recovered receipt.
func TestLegacyAdoptionFailingWaitWarnsOnce(t *testing.T) {
	var buf bytes.Buffer
	h := diag.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetLevel(slog.LevelError)
	log := slog.New(h)
	count := func(level, msg string) int {
		return strings.Count(buf.String(), `"level":"`+level+`","msg":"`+msg+`"`)
	}
	ref := providerconfig.CredentialReference{ID: "ref-1", AccountID: "acct-1", SourceID: "src-1"}
	var wait legacyAdoptionWait
	for _, cause := range []string{"a", "a", "b", "b", "c"} {
		logLegacyAdoption(log, "failed", "codex", ref, cause)
		wait.failed(log, cause, time.Second)
	}
	if count("INFO", "legacy source adoption failed") != 5 || count("WARN", "legacy adoption still failing") != 1 ||
		strings.Contains(buf.String(), `"level":"DEBUG"`) || strings.Contains(buf.String(), `"level":"ERROR"`) {
		t.Fatalf("five failed passes: want 5 INFO, 1 WARN, no DEBUG or ERROR:\n%s", buf.String())
	}
	wait.worked(log)
	wait.worked(log)
	if count("INFO", "legacy adoption retry recovered") != 1 {
		t.Fatalf("want one recovered receipt:\n%s", buf.String())
	}
}
