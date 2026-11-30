package runartifacts

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type expiredEvidenceSources struct{ *stateSources }

func (s expiredEvidenceSources) ReadRun(ctx context.Context, _ seam.OpaqueID) (RunInfo, error) {
	return RunInfo{}, ctx.Err()
}

func TestEvidenceRefreshDeadlineBeforeEnumerationReportsUnknownJobs(t *testing.T) {
	s, _ := startedStore(t.TempDir(), expiredEvidenceSources{stateSources: &stateSources{}}, slog.New(slog.NewTextHandler(&bytes.Buffer{}, nil)))
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	out, err := s.RefreshRunEvidence(ctx, "run")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("refresh error = %v, want context.Canceled", err)
	}
	if out.JobsNotReached != -1 {
		t.Fatalf("jobs not reached = %d, want unknown (-1)", out.JobsNotReached)
	}
}

func TestOutputRefreshDeadlineStopsJobsWithoutPerJobWarnings(t *testing.T) {
	var logs bytes.Buffer
	s := &Store{mem: newMemory(), log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	jobs := make([]seam.JobRecord, 5)
	for i := range jobs {
		jobs[i].JobTarget = seam.JobTarget{JobID: seam.OpaqueID(string(rune('a' + i))), JobAttemptID: "attempt"}
	}
	for pass := 0; pass < 3; pass++ {
		ctx, cancel := context.WithDeadline(context.Background(), time.Now().Add(time.Minute))
		calls := 0
		pending, untouched, err := s.refreshOutputJobs(ctx, "run", jobs, func(context.Context, seam.RunArtifactEvidenceCapture) error {
			calls++
			if calls == 2 {
				cancel()
			}
			return nil
		})
		cancel()
		if !errors.Is(err, context.Canceled) || pending != "" || calls != 2 || untouched != 3 {
			t.Fatalf("pass %d: calls=%d untouched=%d pending=%q err=%v", pass+1, calls, untouched, pending, err)
		}
	}
	if logs.Len() != 0 {
		t.Fatalf("the per-run helper logged timeout receipts instead of leaving them to the sweep:\n%s", logs.String())
	}
	if got := strings.Count(logs.String(), `level=WARN msg="run output evidence refresh incomplete"`); got != 0 {
		t.Fatalf("context expiry emitted %d per-job WARNs:\n%s", got, logs.String())
	}
	if _, _, err := s.refreshOutputJobs(context.Background(), "run", jobs, func(context.Context, seam.RunArtifactEvidenceCapture) error { return nil }); err != nil {
		t.Fatalf("completed pass: %v", err)
	}
	if logs.Len() != 0 {
		t.Fatalf("the per-run helper logged recovery instead of leaving it to the sweep:\n%s", logs.String())
	}
}

func TestOutputRefreshKeepsGenuineFailureWhenContextExpires(t *testing.T) {
	var logs bytes.Buffer
	s := &Store{mem: newMemory(), log: slog.New(slog.NewTextHandler(&logs, nil))}
	job := seam.JobRecord{JobTarget: seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}, State: seam.JobTerminal}
	ctx, cancel := context.WithCancel(context.Background())
	_, _, err := s.refreshOutputJobs(ctx, "run", []seam.JobRecord{job}, func(context.Context, seam.RunArtifactEvidenceCapture) error {
		cancel()
		return errors.New("output store unavailable")
	})
	cancel()
	if err != nil {
		t.Fatalf("genuine job error became a pass error: %v", err)
	}
	if got := strings.Count(logs.String(), `level=WARN msg="run output evidence refresh incomplete"`); got != 1 {
		t.Fatalf("got %d genuine per-job WARNs, want one despite simultaneous cancellation:\n%s", got, logs.String())
	}
}

func TestOutputRefreshKeepsGenuineJobFailureWarning(t *testing.T) {
	var logs bytes.Buffer
	s := &Store{mem: newMemory(), log: slog.New(slog.NewTextHandler(&logs, nil))}
	job := seam.JobRecord{JobTarget: seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}, State: seam.JobTerminal}
	_, _, err := s.refreshOutputJobs(context.Background(), "run", []seam.JobRecord{job}, func(context.Context, seam.RunArtifactEvidenceCapture) error {
		return errors.New("output store unavailable")
	})
	if err != nil {
		t.Fatalf("refresh pass: %v", err)
	}
	if got := strings.Count(logs.String(), `level=WARN msg="run output evidence refresh incomplete"`); got != 1 {
		t.Fatalf("got %d genuine per-job WARNs, want one:\n%s", got, logs.String())
	}
}
