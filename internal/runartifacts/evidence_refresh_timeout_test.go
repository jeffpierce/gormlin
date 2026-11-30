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

func TestOutputRefreshDeadlineStopsJobsAndEscalatesOnce(t *testing.T) {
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
	if got := strings.Count(logs.String(), `msg="run output evidence refresh pass stopped"`); got != 3 {
		t.Fatalf("got %d pass records, want one for each of three passes:\n%s", got, logs.String())
	}
	if got := strings.Count(logs.String(), `level=INFO msg="run output evidence refresh pass stopped"`); got != 1 {
		t.Fatalf("got %d initial INFO pass records, want one:\n%s", got, logs.String())
	}
	if got := strings.Count(logs.String(), `level=WARN msg="run output evidence refresh incomplete"`); got != 0 {
		t.Fatalf("context expiry emitted %d per-job WARNs:\n%s", got, logs.String())
	}
	if got := strings.Count(logs.String(), `level=WARN msg="run output evidence refresh pass stopped"`); got != 1 {
		t.Fatalf("got %d pass WARNs after three consecutive expiries, want one:\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), "jobs_not_reached=3") || !strings.Contains(logs.String(), "runs_not_reached=0") || !strings.Contains(logs.String(), "retry=\"next evidence sweep\"") {
		t.Fatalf("pass receipt lacks remaining work, deadline context, or retry route:\n%s", logs.String())
	}
	if _, _, err := s.refreshOutputJobs(context.Background(), "run", jobs, func(context.Context, seam.RunArtifactEvidenceCapture) error { return nil }); err != nil {
		t.Fatalf("completed pass: %v", err)
	}
	if got := strings.Count(logs.String(), `msg="run output evidence refresh recovered"`); got != 1 {
		t.Fatalf("got %d recovery receipts, want one:\n%s", got, logs.String())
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
