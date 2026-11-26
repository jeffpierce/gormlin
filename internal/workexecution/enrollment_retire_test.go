package workexecution

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Persistent failure ends at the attempt or elapsed bound with one WARN and a recorded abandoned state.
func TestEnrollmentAbandonedAfterBound(t *testing.T) {
	out := &lockedBuffer{}
	e := &Executor{log: slog.New(slog.NewTextHandler(out, &slog.HandlerOptions{Level: slog.LevelDebug})), store: &conversation.Store{},
		backoff: map[string]retryState{}, enrollHolds: map[string]*enrollHold{}, sourceCursor: map[string]string{}}
	cause := at("send_work", errors.New("boom"))
	// A fresh origin each run: abandoned records live in a process-wide registry where the first record of an
	// origin wins, so a fixed origin recorded by an earlier run (go test -count=2) would log no WARN here.
	origin := seam.NewOpaqueID()
	for i := 1; i < maxHoldAttempts; i++ {
		e.hold(origin, cause)
		e.enrollmentHeld(origin, cause, time.Millisecond)
		if e.abandonIfExhausted(origin, cause) {
			t.Fatalf("abandoned early at attempt %d", i)
		}
	}
	e.hold(origin, cause)
	e.enrollmentHeld(origin, cause, time.Millisecond)
	if !e.abandonIfExhausted(origin, cause) {
		t.Fatal("not abandoned at the attempt bound")
	}
	rec, ok := conversation.WorkExecutionAbandonedOf(origin)
	if !ok || rec.Attempts != maxHoldAttempts || !strings.Contains(rec.LastCause, "send_work") {
		t.Fatalf("abandoned record: %+v ok=%v", rec, ok)
	}
	warns := 0
	for _, line := range out.lines() {
		if strings.Contains(line, `msg="enrollment abandoned"`) {
			t.Log(line)
		}
		if strings.Contains(line, "level=WARN") && strings.Contains(line, `msg="enrollment abandoned"`) {
			warns++
		}
	}
	if warns != 1 {
		t.Fatalf("want one abandoned WARN, got %d", warns)
	}
}
