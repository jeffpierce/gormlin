package goals

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) lines() []map[string]any {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(b.buf.String(), "\n") {
		var m map[string]any
		if line != "" && json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

// A wait or a hold long enough to matter is logged once the lock is free, with the goal, the site and the
// site that held the lock when the waiter arrived.
func TestSlowGoalLockIsLogged(t *testing.T) {
	var logs lockedBuffer
	s := lockTestStore(t, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	holding, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		unlock := s.lockGoal("goal-x", "test holder")
		close(holding)
		time.Sleep(700 * time.Millisecond)
		unlock()
	}()
	<-holding
	s.lockGoal("goal-x", "test waiter")()
	<-finished // the holder logs after it releases the lock

	var holder, waiter map[string]any
	for _, line := range logs.lines() {
		if line["msg"] != "goal store lock slow" {
			continue
		}
		switch line["site"] {
		case "test holder":
			holder = line
		case "test waiter":
			waiter = line
		}
	}
	if holder == nil || holder["goal_id"] != "goal-x" || holder["hold_ms"].(float64) < 500 || holder["module"] != "goals" {
		t.Fatalf("no slow-hold line for the holder: %+v", holder)
	}
	if waiter == nil || waiter["wait_ms"].(float64) < 250 || waiter["blocked_by"] != "test holder" {
		t.Fatalf("no slow-wait line naming the holder: %+v", waiter)
	}
}
