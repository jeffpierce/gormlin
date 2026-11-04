package diag

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

func pollRead(log *slog.Logger, corr, key string, digest uint64) {
	BeginPoll(corr, key, "gormlin.test.poll.v1")
	log.Info("bridge: receive", "module", "bridge", "correlation_id", corr)
	DecidePoll(corr, digest) // the reply is posted inside the job, before job.settled
	log.Info("job.settled", "module", "bridge", "correlation_id", corr)
}

func TestPollGateSuppressesIdenticalReads(t *testing.T) {
	var out bytes.Buffer
	h := New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetModules([]string{"bridge"})
	log := slog.New(h)

	pollRead(log, "c1", "k", 7) // first read: released
	pollRead(log, "c2", "k", 7) // identical: dropped
	pollRead(log, "c3", "k", 7) // identical: dropped
	pollRead(log, "c4", "k", 9) // changed: released with the count
	if got := strings.Count(out.String(), "bridge: receive"); got != 2 {
		t.Fatalf("receive lines = %d, want 2 (first and changed)\n%s", got, out.String())
	}
	if !strings.Contains(out.String(), "suppressed_identical=2") {
		t.Fatalf("changed read did not report 2 suppressed identical reads\n%s", out.String())
	}
}

func TestPollGateNeverHoldsWarnings(t *testing.T) {
	var out bytes.Buffer
	h := New(slog.NewTextHandler(&out, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h.SetModules([]string{"bridge"})
	log := slog.New(h)
	BeginPoll("w1", "wk", "s")
	log.Warn("bridge: reply error", "module", "bridge", "correlation_id", "w1")
	if !strings.Contains(out.String(), "reply error") {
		t.Fatal("a warning inside a held read was withheld")
	}
}
