package main

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// parkedGoals stands in for the goal store: each entry is one parked goal's
// due moment; a check-in takes every goal whose moment has passed.
type parkedGoals struct {
	mu       sync.Mutex
	due      map[string]time.Time
	checked  map[string]time.Time
	checkIns int
}

func (p *parkedGoals) checkIn(context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.checkIns++
	now := time.Now()
	for id, at := range p.due {
		if !at.After(now) {
			p.checked[id] = now
			delete(p.due, id)
		}
	}
	return nil
}

func (p *parkedGoals) next(context.Context) (time.Time, bool, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	var next time.Time
	for _, at := range p.due {
		if next.IsZero() || at.Before(next) {
			next = at
		}
	}
	return next, !next.IsZero(), nil
}

func (p *parkedGoals) park(id string, at time.Time) {
	p.mu.Lock()
	p.due[id] = at
	p.mu.Unlock()
}

func (p *parkedGoals) read(id string) (time.Time, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.checked[id], p.checkIns
}

func startCheckIns(t *testing.T, goals *parkedGoals, changes *statewatch.Signal) {
	t.Helper()
	old := goalCheckInGap
	goalCheckInGap = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		runGoalCheckIns(ctx, slog.New(slog.NewTextHandler(io.Discard, nil)), changes.C(), goals.checkIn, goals.next)
	}()
	t.Cleanup(func() { cancel(); <-done; goalCheckInGap = old })
}

func waitCheckedIn(t *testing.T, goals *parkedGoals, id string) time.Time {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		if at, _ := goals.read(id); !at.IsZero() {
			return at
		}
		if time.Now().After(deadline) {
			t.Fatalf("goal %s was not checked in on", id)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestGoalCheckInRunsAtTheDueMomentWithNoOtherEvent(t *testing.T) {
	goals := &parkedGoals{due: map[string]time.Time{}, checked: map[string]time.Time{}}
	due := time.Now().Add(300 * time.Millisecond)
	goals.park("g1", due)
	startCheckIns(t, goals, statewatch.NewSignal())
	at := waitCheckedIn(t, goals, "g1")
	if late := at.Sub(due); late < 0 || late > 200*time.Millisecond {
		t.Fatalf("checked in %s after the goal became due", late)
	}
	_, passes := goals.read("g1")
	time.Sleep(300 * time.Millisecond)
	if _, idle := goals.read("g1"); idle != passes {
		t.Fatalf("%d check-in passes ran with no goal parked and nothing written", idle-passes)
	}
	if passes != 2 {
		t.Fatalf("passes = %d, want the start pass and the due pass", passes)
	}
}

func TestGoalCheckInRearmsForAnEarlierGoalParkedLater(t *testing.T) {
	goals := &parkedGoals{due: map[string]time.Time{}, checked: map[string]time.Time{}}
	goals.park("late", time.Now().Add(time.Hour))
	changes := statewatch.NewSignal()
	startCheckIns(t, goals, changes)
	time.Sleep(100 * time.Millisecond)
	due := time.Now().Add(300 * time.Millisecond)
	goals.park("early", due)
	changes.Raise()
	at := waitCheckedIn(t, goals, "early")
	if late := at.Sub(due); late < 0 || late > 200*time.Millisecond {
		t.Fatalf("the earlier goal was checked in on %s after it became due", late)
	}
	if at, _ := goals.read("late"); !at.IsZero() {
		t.Fatal("the later goal was checked in on early")
	}
}
