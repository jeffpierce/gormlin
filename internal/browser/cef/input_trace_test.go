//go:build windows || darwin || linux

package cef

import (
	"io"
	"log/slog"
	"testing"
	"time"
)

// newTestInputTracer returns a tracer whose log goroutine never starts, so
// the test drives every stage with its own clock.
func newTestInputTracer() *inputTracer {
	t := &inputTracer{notes: make(chan inputNote, inputNotesCap)}
	t.start.Do(func() {})
	t.debug.Store(true)
	return t
}

// The stage machine the Windows, macOS and Linux reporters share: an input
// completes only at the end of a CEF work run that began after its handoff,
// and each pending stage is named where it waits.
func TestInputTraceStages(t *testing.T) {
	tr := newTestInputTracer()
	base := time.Unix(1000, 0)
	at := func(ms int) time.Time { return base.Add(time.Duration(ms) * time.Millisecond) }

	id := tr.dequeued(at(0), inputMouseDown, 3*time.Millisecond, inputTarget{role: 2, handle: 7, native: 0x10})
	if got := tr.stageOf(tr.pending[0]); got != "os_dispatch" {
		t.Fatalf("stage after dequeue = %q", got)
	}
	// A run that began during dispatch (modal/tracking loop) does not complete it.
	run := tr.workBegin(at(1))
	tr.workEnd(at(2), run)
	if len(tr.pending) != 1 {
		t.Fatalf("completed before handoff")
	}
	if since := tr.stuckSince(tr.pending[0]); !since.Equal(at(2)) {
		t.Fatalf("dispatching input should count from the last CEF work, got %v", since.Sub(base))
	}
	tr.handed(at(5), id)
	if got := tr.stageOf(tr.pending[0]); got != "awaiting_cef_work" {
		t.Fatalf("stage after handoff = %q", got)
	}
	run = tr.workBegin(at(9))
	if got := tr.stageOf(tr.pending[0]); got != "cef_work_running" {
		t.Fatalf("stage during work = %q", got)
	}
	tr.workEnd(at(12), run)
	if len(tr.pending) != 0 {
		t.Fatalf("input not completed by the run after its handoff")
	}
	n := <-tr.notes
	if n.kind != noteReceipt || n.rec.id != id || n.workEnd.Sub(n.rec.dequeued) != 12*time.Millisecond {
		t.Fatalf("receipt = %+v", n)
	}
	if tr.st.completed != 1 || tr.st.maxAwait != 4*time.Millisecond || tr.st.workRuns != 2 {
		t.Fatalf("stats = %+v", tr.st)
	}
}

// A handed input with no CEF work for longer than the bound is marked stuck
// once, and the run that finally follows reports its recovery.
func TestInputTraceStuckAndRecovered(t *testing.T) {
	tr := newTestInputTracer()
	base := time.Now()
	id := tr.dequeued(base, inputKeyDown, -1, inputTarget{role: 1})
	tr.handed(base, id)
	h := &Host{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	tr.checkStuck(h, base.Add(inputStuckAfter-time.Millisecond))
	if tr.pending[0].warned {
		t.Fatalf("stuck before the bound")
	}
	tr.checkStuck(h, base.Add(inputStuckAfter+time.Millisecond))
	tr.checkStuck(h, base.Add(inputStuckAfter+300*time.Millisecond))
	if !tr.pending[0].warned || tr.st.stuck != 1 {
		t.Fatalf("handed input past the bound: warned=%v stuck=%d", tr.pending[0].warned, tr.st.stuck)
	}
	run := tr.workBegin(base.Add(3 * time.Second))
	tr.workEnd(base.Add(3*time.Second+time.Millisecond), run)
	<-tr.notes // the DEBUG receipt
	if n := <-tr.notes; n.kind != noteRecovered || n.count != 1 || n.rec.id != id {
		t.Fatalf("recovery note = %+v", n)
	}
}
