package dag

import (
	"context"
	"testing"
	"time"
)

// An admission that entered and was interrupted keeps its Jobs use for a
// recovery nobody runs, so the admission drain never finishes on its own (the
// hung 0.1.247 restart). Shutdown names it, releases it, and the drain
// completes; a live admission (no finish yet) is left alone and stays named.
func TestReleaseHeldAdmissionsLetsTheShutdownDrainFinish(t *testing.T) {
	s, _ := peerStoresFixture(t)
	ctx := context.Background()
	held, err := s.beginPreparedAdmission(ctx, "run", "task", "attempt", "command")
	if err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() { _ = recover() }()
		defer held.finish()
		held.enter()
		panic("interrupted inside the admission")
	}()
	live, err := s.beginPreparedAdmission(ctx, "run", "live-task", "live-attempt", "live-command")
	if err != nil {
		t.Fatal(err)
	}
	done := s.BeginAdmissionDrain()
	total, named := s.PendingShutdownUses("admission")
	if total != 2 || len(named) != 2 {
		t.Fatalf("pending before release: total %d named %+v", total, named)
	}
	released := s.ReleaseHeldAdmissions()
	if len(released) != 1 || released[0].TaskID != "task" || released[0].AttemptID != "attempt" || released[0].Cause != "entered_not_returned" {
		t.Fatalf("released: %+v", released)
	}
	select {
	case <-done:
		t.Fatal("drain finished while a live admission was still entered")
	default:
	}
	if total, named = s.PendingShutdownUses("admission"); total != 1 || len(named) != 1 || named[0].Cause != "running" || named[0].TaskID != "live-task" {
		t.Fatalf("pending after release: total %d named %+v", total, named)
	}
	live.finish()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("drain did not finish once the held use was released and the live one returned")
	}
}
