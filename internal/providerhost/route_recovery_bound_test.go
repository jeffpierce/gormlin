package providerhost

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/providerruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// An unchanged recovery failure retried every ~10 s forever, three WARNs a try
// (2026-11-03 witness). Each try is one INFO line with its cause, WARN once at
// the bound, then parked; a changed route row releases the park.
func TestRecoveryFailureStreakIsBoundedAndQuiet(t *testing.T) {
	var out bytes.Buffer
	r := &routeRecovery{log: slog.New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug})),
		next: map[string]time.Time{}, backoff: map[string]time.Duration{}, blocked: map[string]recoveryDependency{}, invalid: map[string]int{}}
	row := providerruntime.RouteUnavailable{RouteInstanceID: "route-1", RouteTypeID: seam.OpaqueID("RT-OPENAI-COMPAT-HTTP"),
		Generation: 1, Cause: "metadata_generation_unavailable"}
	for attempt := 1; attempt <= recoveryRetryBound+2; attempt++ {
		if quiet := r.repeating("route-1", row); quiet != (attempt > 1) {
			t.Fatalf("attempt %d quiet=%t", attempt, quiet)
		}
		note := r.recordRecoveryFailure("route-1", row, "metadata_generation_unavailable", "", nil, slog.Attr{})
		r.logRecoveryFailure("route-1", row, uint64(attempt), "metadata_generation_unavailable", 0, note)
		if note.bound != (attempt == recoveryRetryBound) {
			t.Fatalf("attempt %d bound=%t", attempt, note.bound)
		}
		if parked := note.retry == recoveryParkedRetry; parked != (attempt >= recoveryRetryBound) {
			t.Fatalf("attempt %d retry=%s", attempt, note.retry)
		}
	}
	text := out.String()
	if got := strings.Count(text, "level=WARN"); got != 1 {
		t.Fatalf("WARN lines = %d, want 1 (bound reached; the first failure is INFO):\n%s", got, text)
	}
	if !strings.Contains(text, `level=WARN msg="provider route recovery retry bound reached"`) {
		t.Fatalf("bound was not reported:\n%s", text)
	}
	if until := time.Until(r.next["route-1"]); until < recoveryParkedRetry-time.Minute {
		t.Fatalf("parked route is due again in %s", until)
	}
	edited := row
	edited.Generation = 2
	r.releaseChangedStreak("route-1", edited)
	if _, parked := r.next["route-1"]; parked || r.repeating("route-1", edited) {
		t.Fatal("a changed route row did not release the park")
	}
}
