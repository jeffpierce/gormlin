package main

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// Each held wake is logged once with its goal, job, attempt and cause: not again on every pass, and not again
// because another goal's held wake changed.
func TestGoalChildWakeWatchLogsEachHeldWakeOnce(t *testing.T) {
	gap, fallback := childWakeRecheckGap, childWakeFallback
	childWakeRecheckGap, childWakeFallback = time.Millisecond, statewatch.Backoff{First: time.Millisecond, Max: time.Millisecond}
	defer func() { childWakeRecheckGap, childWakeFallback = gap, fallback }()
	held := func(goal seam.OpaqueID, cause string) error {
		return goalruntime.HeldChildWake{GoalID: goal, Job: seam.JobTarget{JobID: "job-" + goal, JobAttemptID: "attempt-" + goal}, Err: errors.New(cause)}
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	passes := 0
	retry := func(context.Context) error {
		passes++
		switch {
		case passes > 6:
			cancel()
			return nil
		case passes > 3:
			return errors.Join(errors.Join(held("a", "paused"), held("b", "claimed")), errors.New("job unreadable"))
		}
		return errors.Join(nil, held("a", "paused"))
	}
	var logs bytes.Buffer
	w := &windowStartup{ctx: ctx, log: slog.New(slog.NewTextHandler(&logs, nil)), published: true,
		normal: &windowNormal{retryChildWakes: retry, childWakeRetry: make(chan struct{}), stateHub: statewatch.NewHub()}}
	w.watchGoalChildWakes()
	for _, line := range []string{"goal_id=a job_id=job-a job_attempt_id=attempt-a cause=paused", "goal_id=b job_id=job-b job_attempt_id=attempt-b cause=claimed", `module=goals cause="job unreadable"`} {
		if n := strings.Count(logs.String(), line); n != 1 {
			t.Errorf("%q logged %d times in 6 passes, want 1\n%s", line, n, logs.String())
		}
	}
}
