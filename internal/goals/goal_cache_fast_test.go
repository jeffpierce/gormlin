package goals

import (
	"log/slog"
	"testing"
	"time"
)

// The first goal listing of a process lists the goals from their history sidecars, without the jobs index, and
// the index is asked afterwards to confirm the list ("goal list confirmed against the jobs index").
func TestFirstGoalListDoesNotNeedTheJobsIndex(t *testing.T) {
	var logs lockedBuffer
	first := lockTestStore(t, nil)
	a, b := lockTestCreate(t, first, "conv-a"), lockTestCreate(t, first, "conv-b")

	// A new process on the same files: its goal cache is empty and its jobs index unbuilt.
	s := NewStore(first.homes, originalTarget{}, slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelInfo})))
	goals, err := s.all()
	if err != nil || len(goals) != 2 || goals[0].id() != a.GoalID || goals[1].id() != b.GoalID {
		t.Fatalf("first listing = %d goals, err %v", len(goals), err)
	}
	find := func(msg string) map[string]any {
		for _, line := range logs.lines() {
			if line["msg"] == msg {
				return line
			}
		}
		return nil
	}
	if built := find("goal cache built"); built == nil || built["source"] != "sidecars" || built["goals"].(float64) != 2 {
		t.Fatalf("goal cache built line = %+v", built)
	}
	deadline := time.Now().Add(10 * time.Second)
	for find("goal list confirmed against the jobs index") == nil {
		if time.Now().After(deadline) {
			t.Fatalf("the list was never confirmed against the jobs index; log: %+v", logs.lines())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if missing := find("goal list was missing goals the jobs index holds"); missing != nil {
		t.Fatalf("sidecar listing missed goals: %+v", missing)
	}
}
