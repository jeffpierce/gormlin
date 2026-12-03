package ollama

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Review of gormlin_bugs:547 on a second adapter (ollama, not anthropic): a
// requested cancel is an INFO cancelled receipt naming the actor; a cancel
// nobody requested, a deadline and a dropped connection stay loud.
func TestReviewOllamaCancelClasses(t *testing.T) {
	for _, c := range []struct {
		name       string
		cancelWith func() (context.Context, context.CancelFunc, func())
		outcome    seam.UnitOutcome
		level      slog.Level
		must       bool
		appear     string
	}{
		{"requested", func() (context.Context, context.CancelFunc, func()) {
			ctx, cc := context.WithCancelCause(context.Background())
			return ctx, func() {}, func() {
				cc(seam.CancelRequest{Actor: "operator", Via: "message.cancel", Reason: "operator stopped the turn"})
			}
		}, seam.UnitOutcomeCancelled, slog.LevelInfo, false, "cancelled by operator via message.cancel"},
		{"unrequested_parent_failed", func() (context.Context, context.CancelFunc, func()) {
			ctx, cc := context.WithCancelCause(context.Background())
			return ctx, func() {}, func() { cc(errors.New("parent failed: journal unavailable")) }
		}, seam.UnitOutcomeCancelled, slog.LevelWarn, true, "parent failed"},
		{"unrequested_no_cause", func() (context.Context, context.CancelFunc, func()) {
			ctx, cc := context.WithCancel(context.Background())
			return ctx, func() {}, cc
		}, seam.UnitOutcomeCancelled, slog.LevelWarn, true, "nobody requested"},
		{"deadline", func() (context.Context, context.CancelFunc, func()) {
			ctx, cc := context.WithTimeout(context.Background(), 150*time.Millisecond)
			return ctx, cc, func() {}
		}, seam.UnitOutcomeTimeout, slog.LevelError, true, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			events := unitEvents(t, UnitKindAttempt)
			ctx, release, fire := c.cancelWith()
			defer release()
			adapter, req := fakeLocalOllama(t, func(w http.ResponseWriter, r *http.Request) {
				fire()
				select {
				case <-r.Context().Done():
				case <-time.After(3 * time.Second):
				}
			})
			_, _ = adapter.Dispatch(ctx, req, &ollamaTestSink{})
			got := events()
			if len(got) != 1 {
				t.Fatalf("attempt events = %d", len(got))
			}
			ev := got[0]
			t.Logf("%s: outcome=%s level=%v must=%v cause=%+v", c.name, ev.Outcome, ev.Level, ev.MustRecord, ev.Cause)
			if ev.Outcome != c.outcome || ev.Level != c.level || ev.MustRecord != c.must {
				t.Fatalf("outcome=%s level=%v must=%v; want %s %v %v", ev.Outcome, ev.Level, ev.MustRecord, c.outcome, c.level, c.must)
			}
			if !strings.Contains(fmt.Sprint(ev.Cause, ev.Fields), c.appear) {
				t.Fatalf("cause/fields do not name %q: %+v %v", c.appear, ev.Cause, ev.Fields)
			}
		})
	}
}
