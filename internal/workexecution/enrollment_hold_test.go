package workexecution

import (
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// An enrollment held again and again for the same cause warns once per origin
// and cause, carries what it waited on, and logs one line when it advances.
func TestEnrollmentHoldWarnsOncePerCause(t *testing.T) {
	out := &lockedBuffer{}
	e := &Executor{log: slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug})),
		backoff: map[string]retryState{}, enrollHolds: map[string]*enrollHold{}}
	held := at("read_child_outcome_sources", seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The child's retained outcome sources cannot be verified.",
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/conversation", Type: "child_decision_history", Message: "work replay: transcript mutation is in progress"}})
	other := at("open_producer", fmt.Errorf("producer: %w", errors.New("producer resource is not open")))
	for _, origin := range []seam.OpaqueID{"origin-a", "origin-b"} {
		for _, err := range []error{held, held, other, held} {
			e.hold(origin, err)
			e.enrollmentHeld(origin, err, 3*time.Millisecond)
		}
	}
	e.clearHold("origin-a")
	e.enrollmentAdvanced("origin-a", 2*time.Millisecond)
	e.enrollmentAdvanced("origin-c", time.Millisecond) // never held: no line
	var warns, debugs, infos int
	for _, line := range out.lines() {
		t.Log(line)
		switch {
		case strings.Contains(line, "level=WARN"):
			warns++
			if strings.Contains(line, "child_decision_history") && !strings.Contains(line, "transcript mutation is in progress") {
				t.Errorf("held line lacks its inner cause: %s", line)
			}
		case strings.Contains(line, "level=DEBUG"):
			debugs++
		case strings.Contains(line, `msg="enrollment advanced"`):
			infos++
			if !strings.Contains(line, "work_origin_id=origin-a") || !strings.Contains(line, "held_attempts=4") {
				t.Errorf("advance line: %s", line)
			}
		}
	}
	if warns != 4 || debugs != 4 || infos != 1 {
		t.Fatalf("want 4 WARN (2 origins x 2 causes), 4 DEBUG repeats, 1 advance INFO; got %d, %d, %d", warns, debugs, infos)
	}
}
