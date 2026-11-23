package main

import (
	"bytes"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// A drain that never settles still lets the shutdown return inside the shared
// budget, the budget is shared (the second wait gets what is left, not another
// full budget), and the pending names are logged with the effect.
func TestShutdownBudgetBoundsADrainThatNeverSettles(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	budget := newShutdownBudget(log, 300*time.Millisecond)
	w := &windowStartup{log: log}
	never := make(chan struct{})
	var ticks atomic.Int32
	started := time.Now()
	drained := awaitDAGDeletionGuards("dag-admission-drain", never, func() {}, budget, func() { ticks.Add(1) })
	w.logDrain("dag-admission-drain", "dag", drained, started, 2, []string{"run=r task=t attempt=a cause=unresolved_effect"})
	second := awaitDAGDeletionGuards("dag-worktree-offer-drain", never, func() {}, budget, nil)
	if drained || second {
		t.Fatalf("a drain that never settles reported done: %v %v", drained, second)
	}
	if elapsed := time.Since(started); elapsed > 1500*time.Millisecond {
		t.Fatalf("shutdown waits were not bounded: %v", elapsed)
	}
	if ticks.Load() == 0 {
		t.Fatal("the held-admission release never polled during the wait")
	}
	if got := budget.timedOut(); len(got) != 2 {
		t.Fatalf("timed out list: %v", got)
	}
	out := logs.String()
	for _, want := range []string{"shutdown drain timed out", "pending_count=2", "run=r task=t attempt=a cause=unresolved_effect", "the next boot settles them as interrupted"} {
		if !strings.Contains(out, want) {
			t.Errorf("log lacks %q:\n%s", want, out)
		}
	}
}

// A step that hangs is abandoned with a WARN; one that finishes is timed.
func TestShutdownBudgetAbandonsAHungStep(t *testing.T) {
	var logs bytes.Buffer
	budget := newShutdownBudget(slog.New(slog.NewTextHandler(&logs, nil)), 200*time.Millisecond)
	release := make(chan struct{})
	defer close(release)
	if !budget.step("quick", func() {}) {
		t.Fatal("a quick step was abandoned")
	}
	started := time.Now()
	if budget.step("hung", func() { <-release }) {
		t.Fatal("a hung step reported done")
	}
	if time.Since(started) > time.Second {
		t.Fatalf("hung step was not bounded: %v", time.Since(started))
	}
	for _, want := range []string{"shutdown stage timing", "stage=quick", "shutdown step abandoned", "stage=hung"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("log lacks %q:\n%s", want, logs.String())
		}
	}
}
