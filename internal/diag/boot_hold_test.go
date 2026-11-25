package diag

// The 0.1.645 boot (gormlin:194) lost the jobs layout migration receipt: homes.Open logged it at INFO while the
// floor was still the WARN default, before the configured level was read. These rows pin the hold that keeps
// such records until the level is known.

import (
	"context"
	"log/slog"
	"testing"
)

func heldAttr(r slog.Record) bool {
	held := false
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == AttrHeld {
			held = a.Value.Bool()
		}
		return true
	})
	return held
}

func TestHeldRecordsAreWrittenAtTheConfiguredLevel(t *testing.T) {
	sink := &captureHandler{}
	handler := New(sink)
	handler.HoldBelowFloor(0)
	log := slog.New(handler).With("session_id", "s") // derived handlers share the hold
	log.Info("jobs layout migration finished", AttrModule, "jobs", AttrReceipt, true)
	log.Debug("quiet", AttrModule, "jobs")
	log.Warn("passes the floor", AttrModule, "jobs")
	wantMessages(t, "while held", sink, "passes the floor")

	handler.SetLevel(slog.LevelInfo)
	out, ok := handler.ReleaseHeld(false)
	if !ok || out.Held != 2 || out.Written != 1 || out.BelowLevel != 1 || out.Overflow != 0 {
		t.Fatalf("release = %+v ok=%v, want held 2, written 1, below_level 1", out, ok)
	}
	wantMessages(t, "after release", sink, "passes the floor", "jobs layout migration finished")
	if !heldAttr(sink.snapshot()[1]) {
		t.Fatalf("released record lacks %s=true", AttrHeld)
	}
	log.Info("after", AttrModule, "jobs")
	wantMessages(t, "hold ended", sink, "passes the floor", "jobs layout migration finished", "after")
	if _, again := handler.ReleaseHeld(false); again {
		t.Fatal("a second release reported held records")
	}
}

func TestReleaseAllWritesEveryHeldRecordAndCountsOverflow(t *testing.T) {
	sink := &captureHandler{}
	handler := New(sink)
	handler.HoldBelowFloor(2)
	log := slog.New(handler)
	log.Info("one", AttrModule, "jobs")
	log.Debug("two", AttrModule, "jobs")
	log.Info("three", AttrModule, "jobs")
	log.Log(context.Background(), LevelTrace, "trace is never held", AttrModule, "jobs")
	out, ok := handler.ReleaseHeld(true)
	if !ok || out.Held != 2 || out.Written != 2 || out.Overflow != 1 {
		t.Fatalf("release = %+v ok=%v, want held 2, written 2, overflow 1", out, ok)
	}
	wantMessages(t, "release all", sink, "one", "two")
}

func TestNoHoldWithoutArming(t *testing.T) {
	sink := &captureHandler{}
	handler := New(sink)
	slog.New(handler).Info("dropped by the floor", AttrModule, "jobs")
	if _, ok := handler.ReleaseHeld(true); ok {
		t.Fatal("an unarmed handler reported a release")
	}
	wantMessages(t, "unarmed", sink)
}
