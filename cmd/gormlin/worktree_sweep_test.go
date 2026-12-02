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
