package main

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type unreadableSweepSettings struct{ stop context.CancelFunc }

func (s unreadableSweepSettings) ReadStorageSettings(context.Context) (seam.StorageSettings, error) {
	s.stop()
	return seam.StorageSettings{}, errors.New("saved worktree settings unavailable")
}

func TestSweepReportsLostSettingsAndJobStoreAtErrorWithCause(t *testing.T) {
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	var rows strings.Builder
	log := slog.New(slog.NewTextHandler(&rows, nil))
	runWorktreeSweeps(ctx, log, new(dag.Store), unreadableSweepSettings{stop: stop})
	for _, want := range []string{
		`level=ERROR msg="DAG worktree sweep settings unreadable"`,
		"saved worktree settings unavailable",
		`level=ERROR msg="DAG startup worktree sweep deferred"`,
		"The jobs home is not open",
	} {
		if !strings.Contains(rows.String(), want) {
			t.Errorf("missing %q: %s", want, rows.String())
		}
	}
}

func TestSweepFailuresReportOneErrorAndOneRecoveryPerStreak(t *testing.T) {
	ctx := context.Background()
	var rows strings.Builder
	log := slog.New(slog.NewTextHandler(&rows, nil))
	for _, label := range []string{"settings", "deferred"} {
		var streak sweepFailureStreak
		for _, err := range []error{errors.New("cause A"), errors.New("cause B"), errors.New("cause C"), nil, nil, errors.New("cause D"), nil} {
			streak.observe(ctx, log, err, label+" failed", label+" recovered")
		}
		var levels []string
		for _, line := range strings.Split(rows.String(), "\n") {
			if strings.Contains(line, label+" failed") || strings.Contains(line, label+" recovered") {
				levels = append(levels, strings.Fields(line)[1])
			}
		}
		if strings.Join(levels, ",") != "level=ERROR,level=INFO,level=INFO,level=INFO,level=ERROR,level=INFO" ||
			!strings.Contains(rows.String(), `cause="cause C" failures=3`) ||
			!strings.Contains(rows.String(), label+` recovered" module=dag failures=3`) {
			t.Fatalf("incorrect failure/recovery streak: %s", rows.String())
		}
	}
}
