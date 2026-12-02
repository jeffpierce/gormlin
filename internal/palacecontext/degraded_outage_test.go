package palacecontext

// degraded_outage_test.go — gormlin_bugs:545 / gormlin:284 (3): a persistent
// failure degrades every chat turn's automatic context. Before this every
// degraded turn logged WARN; now the streak is one WARN (3rd turn, naming its
// distinct causes), every degraded turn is still logged at INFO with its
// causes, and the first prepared turn logs one INFO recovered line. Fails on
// a07a5b834 (10 WARN).

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/palace"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func degradedFixture(failure func(turn int64) error) (*Service, *bytes.Buffer, *atomic.Bool) {
	var down atomic.Bool
	var turn atomic.Int64
	var logs bytes.Buffer
	service := New(nil, ScopedWhiffFunc(func(context.Context, string, string) (palace.WhiffPayload, error) {
		if down.Load() {
			return palace.WhiffPayload{}, failure(turn.Add(1))
		}
		return palace.WhiffPayload{}, nil
	}), slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	return service, &logs, &down
}

func prepareTurns(service *Service, n int) {
	for i := 0; i < n; i++ {
		_, _ = service.PreparePalaceTurnContext(context.Background(), seam.PalaceTurnContextRequest{
			Database: "main", Prompt: "this prompt is long enough", ConversationID: "c1"})
	}
}

func countLines(logs *bytes.Buffer, parts ...string) int {
	n := 0
	for _, line := range strings.Split(logs.String(), "\n") {
		all := line != ""
		for _, part := range parts {
			all = all && strings.Contains(line, part)
		}
		if all {
			n++
		}
	}
	return n
}

const degradedMsg = `"msg":"palace automatic context degraded"`

func TestAutomaticContextDegradedWarnsOncePerOutage(t *testing.T) {
	service, logs, down := degradedFixture(func(turn int64) error {
		if turn%2 == 0 {
			return fmt.Errorf("whiff read: %w", context.DeadlineExceeded) // alternating causes: still one streak
		}
		return errors.New("whiff read failed")
	})
	down.Store(true)
	prepareTurns(service, 10)
	down.Store(false)
	prepareTurns(service, 2)
	warns, infos := countLines(logs, `"level":"WARN"`), countLines(logs, degradedMsg, `"level":"INFO"`)
	recovered := countLines(logs, `"msg":"palace automatic context recovered"`, `"level":"INFO"`, `"degraded_turns":10`)
	if warns != 1 || countLines(logs, degradedMsg, `"level":"WARN"`, `"consecutive_degraded":3`) != 1 || infos != 9 || recovered != 1 {
		t.Fatalf("10 degraded turns then 2 prepared: %d WARN (want 1, at the 3rd), %d INFO degraded (want 9), %d recovered (want 1):\n%s",
			warns, infos, recovered, logs.String())
	}
	if countLines(logs, degradedMsg, `"level":"WARN"`, "whiff:read_failed", "whiff:deadline_exceeded") != 1 {
		t.Fatalf("the WARN does not name the distinct causes of the streak:\n%s", logs.String())
	}
}

// A whiff that reports itself degraded already carries its outage's WARN (its
// unit event, or recall's query-embedding episode): the context line counts the
// turn at INFO and names that owner.
func TestAutomaticContextDegradedWhiffLeavesTheWarnToItsOwner(t *testing.T) {
	service, logs, down := degradedFixture(func(int64) error { return WhiffDegraded("segmentation_degraded") })
	down.Store(true)
	prepareTurns(service, 6)
	down.Store(false)
	prepareTurns(service, 1)
	if warns := countLines(logs, `"level":"WARN"`); warns != 0 ||
		countLines(logs, degradedMsg, `"level":"INFO"`, `"outage_warn_owner"`) != 6 ||
		countLines(logs, `"msg":"palace automatic context recovered"`, `"degraded_turns":6`) != 1 {
		t.Fatalf("6 whiff-degraded turns: %d WARN from the context line (want 0), and want 6 INFO naming the owner and 1 recovered:\n%s", warns, logs.String())
	}
}
