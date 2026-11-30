package jobs

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestJobsForRunExpiredContextStopsWithoutItemWarning(t *testing.T) {
	var logs bytes.Buffer
	s := newStore(nil, nil, slog.New(slog.NewTextHandler(&logs, nil)))
	s.runs.built = true
	s.runs.byRun = map[seam.OpaqueID]map[seam.OpaqueID]struct{}{"run": {"job-1": {}, "job-2": {}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := s.JobsForRun(ctx, "run")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("JobsForRun ignored cancellation: %v", err)
	}
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("context cancellation produced a retained-job warning:\n%s", logs.String())
	}
}
