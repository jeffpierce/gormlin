package anthropic

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// gormlin_bugs:547: the operator stopped a Prime turn while its request was in
// flight, and this adapter's attempt wrote WARN "cancelled ERR-CANCELLED".
// The real adapter against a local server: a requested cancel is an INFO
// receipt naming who asked; a cancel nobody requested keeps its WARN and
// names its cause.
func TestAttemptCancelledInFlightNamesWhetherItWasRequested(t *testing.T) {
	for _, c := range []struct {
		name, level, mustAppear string
		cause                   error
	}{
		{"requested", "INFO", "cancelled by operator via message.cancel", seam.CancelRequest{Actor: seam.CancelActorOperator, Via: "message.cancel"}},
		{"unrequested", "WARN", "nobody requested it: connection to the parent dropped", fmt.Errorf("connection to the parent dropped: %w", context.Canceled)},
	} {
		t.Run(c.name, func(t *testing.T) {
			ctx, cancel := context.WithCancelCause(context.Background())
			defer cancel(nil)
			recs, logs := attemptRecords(t, ctx, seam.DispatchRequest{}, func(http.ResponseWriter) {
				cancel(c.cause) // the stop lands while the request is in flight
				time.Sleep(200 * time.Millisecond)
			})
			if len(recs) != 1 {
				t.Fatalf("attempt records = %d:\n%s", len(recs), logs)
			}
			cause, chain := causeOf(recs[0])
			text := cause["detail"].(string) + " " + chain
			if recs[0]["outcome"] != "cancelled" || recs[0]["level"] != c.level || !strings.Contains(text, c.mustAppear) {
				t.Fatalf("attempt = %v at %v, cause %q; want cancelled at %s naming %q", recs[0]["outcome"], recs[0]["level"], text, c.level, c.mustAppear)
			}
		})
	}
}
