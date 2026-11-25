package goalruntime

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// messageCounter counts log records by message.
type messageCounter struct {
	mu sync.Mutex
	n  map[string]int
}

func (c *messageCounter) Enabled(context.Context, slog.Level) bool { return true }
func (c *messageCounter) Handle(_ context.Context, r slog.Record) error {
	c.mu.Lock()
	c.n[r.Message]++
	c.mu.Unlock()
	return nil
}
func (c *messageCounter) WithAttrs([]slog.Attr) slog.Handler { return c }
func (c *messageCounter) WithGroup(string) slog.Handler      { return c }
func (c *messageCounter) take(msg string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := c.n[msg]
	c.n[msg] = 0
	return n
}

// A held child wake is rechecked over a home whose archive holds thousands of
// jobs (gormlin_bugs:270: live, 20k archived jobs, one goal with 8 held wakes,
// 9 archive scans every 30 s while idle). A recheck reads the hot goals from
// the goal cache and lists no archive; a goal change still reaches the reader
// at once and raises the goal-write signal the recheck wakes on.
func TestHeldChildWakeRecheckListsNoArchive(t *testing.T) {
	const archived = 2000
	counter := &messageCounter{n: map[string]int{}}
	r, c, h, goal, job, _ := childWakeRetryFixtureLogged(t, slog.New(counter))
	seeded := time.Now()
	for i := 0; i < archived; i++ {
		id := string(seam.NewOpaqueID())
		if err := h.Jobs.Write(jobfiles.Job{ID: id, Kind: "command", State: jobfiles.StateDone, Body: json.RawMessage(`{}`)}); err != nil {
			t.Fatal(err)
		}
		if err := h.Jobs.Archive(id); err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("seeded %d archived jobs in %s", archived, time.Since(seeded).Round(time.Millisecond))
	failed := errors.New("selection unavailable")
	selectFailed := func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error) {
		return seam.RouteModelCoordinate{}, 0, failed
	}
	if err := r.ObserveChildJobTerminal(context.Background(), context.Background(), c, job, selectFailed); !errors.Is(err, failed) {
		t.Fatalf("first owner error: %v", err)
	}
	counter.take("retained jobs scan")
	counter.take("goal child wakes listed")
	const passes = 5
	started := time.Now()
	for i := 0; i < passes; i++ {
		if err := r.RetryChildJobWakes(context.Background(), context.Background(), c, syntheticChildRoute); err == nil || !strings.Contains(err.Error(), "lifecycle changed") {
			t.Fatalf("pass %d: wake not held: %v", i, err)
		}
	}
	scans, listed := counter.take("retained jobs scan"), counter.take("goal child wakes listed")
	t.Logf("%d rechecks of a held wake: %d retained jobs scans, %d goal-cache listings, %s per recheck",
		passes, scans, listed, (time.Since(started) / passes).Round(time.Microsecond))
	if scans != 0 {
		t.Fatalf("a recheck of a held wake listed the jobs archive %d times in %d passes", scans, passes)
	}
	if listed < passes {
		t.Fatalf("recheck receipts: %d for %d passes", listed, passes)
	}

	changes := r.store.Subscribe()
	defer changes.Close()
	if _, err := r.store.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "pause", Action: seam.GoalPause, GoalID: goal.GoalID},
		seam.GoalCommandContext{Actor: seam.GoalActorOperator, PrincipalID: "p", DirectHumanRequest: true}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-changes.C():
	default:
		t.Fatal("a goal change did not raise the goal-write signal a held wake's recheck waits on")
	}
	page, err := r.ReadGoal(context.Background(), seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Limit: 1})
	if err != nil || len(page.Goals) != 1 || page.Goals[0].State != seam.GoalPaused {
		t.Fatalf("goal view after the change: %+v %v", page, err)
	}
	if scans := counter.take("retained jobs scan"); scans != 0 {
		t.Fatalf("the goal change and its read listed the jobs archive %d times", scans)
	}
}
