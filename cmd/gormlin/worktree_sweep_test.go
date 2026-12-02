package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type sweepSettingsReaderFunc func(context.Context) (seam.StorageSettings, error)

func (f sweepSettingsReaderFunc) ReadStorageSettings(ctx context.Context) (seam.StorageSettings, error) {
	return f(ctx)
}

func TestSweepSettingsReadFailureIsInfoAndRetainsLastPolicy(t *testing.T) {
	ctx := context.Background()
	var rows strings.Builder
	log := slog.New(slog.NewTextHandler(&rows, nil))
	var p worktreeSweepSettings
	state := seam.StorageSettings{DeleteFinishedWorktreesAfterHours: 42, WorktreeCleanupEveryHours: 0}
	var readErr error
	read := sweepSettingsReaderFunc(func(context.Context) (seam.StorageSettings, error) { return state, readErr })
	p.read(ctx, log, read)
	state, readErr = seam.StorageSettings{}, errors.New("saved worktree settings unavailable")
	age, every := p.read(ctx, log, read)
	if age != 42*time.Hour || every != 0 {
		t.Errorf("last policy lost: age=%v every=%v", age, every)
	}
	if !strings.Contains(rows.String(), `level=INFO msg="DAG worktree sweep settings unreadable"`) ||
		!strings.Contains(rows.String(), "saved worktree settings unavailable") {
		t.Errorf("read failure not accurately reported: %s", rows.String())
	}
}

func TestSweepWithScheduledRetryReportsStartupFailureAsInfo(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var rows strings.Builder
	log := slog.New(slog.NewTextHandler(&rows, nil))
	read := sweepSettingsReaderFunc(func(context.Context) (seam.StorageSettings, error) {
		stop()
		return seam.StorageSettings{WorktreeCleanupEveryHours: 6}, nil
	})
	runWorktreeSweeps(ctx, log, new(dag.Store), read)
	if !strings.Contains(rows.String(), `level=INFO msg="DAG startup worktree sweep deferred"`) ||
		!strings.Contains(rows.String(), "The jobs home is not open") {
		t.Fatalf("scheduled cleanup failure not reported accurately: %s", rows.String())
	}
}

func TestSweepWithoutScheduledRetryReportsStartupFailureAsError(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var rows strings.Builder
	log := slog.New(slog.NewTextHandler(&rows, nil))
	read := sweepSettingsReaderFunc(func(context.Context) (seam.StorageSettings, error) {
		stop()
		return seam.StorageSettings{WorktreeCleanupEveryHours: 0}, nil
	})
	runWorktreeSweeps(ctx, log, new(dag.Store), read)
	for _, want := range []string{
		`level=ERROR msg="DAG startup worktree sweep deferred"`,
		"The jobs home is not open",
		"no scheduled retry",
	} {
		if !strings.Contains(rows.String(), want) {
			t.Errorf("missing %q: %s", want, rows.String())
		}
	}
}

func TestSweepFailureStreakWarnsOnceAtThirdFailureOrThirtySeconds(t *testing.T) {
	ctx := context.Background()
	start := time.Unix(100, 0)
	for _, tc := range []struct {
		name   string
		second time.Duration
		levels string
	}{
		{"third failure", time.Second, "level=INFO,level=INFO,level=WARN,level=INFO,level=INFO"},
		{"thirty seconds", 30 * time.Second, "level=INFO,level=WARN,level=INFO,level=INFO,level=INFO"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rows strings.Builder
			log := slog.New(slog.NewTextHandler(&rows, nil))
			var streak sweepFailureStreak
			for i, at := range []time.Duration{0, tc.second, 31 * time.Second, 32 * time.Second} {
				streak.observe(ctx, log, start.Add(at), errors.New([]string{"cause A", "cause B", "cause C", "cause D"}[i]), false, "failed", "recovered")
			}
			streak.observe(ctx, log, start.Add(time.Minute), nil, false, "failed", "recovered")
			streak.observe(ctx, log, start.Add(time.Minute), nil, false, "failed", "recovered")
			var levels []string
			for _, line := range strings.Split(strings.TrimSpace(rows.String()), "\n") {
				levels = append(levels, strings.Fields(line)[1])
			}
			if strings.Join(levels, ",") != tc.levels || !strings.Contains(rows.String(), `cause="cause D" failures=4`) ||
				!strings.Contains(rows.String(), `msg=recovered module=dag failures=4`) {
				t.Fatalf("incorrect failure/recovery streak: %s", rows.String())
			}
		})
	}
}
