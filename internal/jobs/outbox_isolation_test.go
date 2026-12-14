package jobs

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func outboxIsolationFixture(t *testing.T) (*Store, *bytes.Buffer) {
	t.Helper()
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return NewStore(h, log), &logs
}

func finishOutboxIsolationJob(t *testing.T, s *Store, jobID seam.OpaqueID) (seam.JobTarget, seam.JobResultOutboxRecord) {
	t.Helper()
	target := seam.JobTarget{JobID: jobID, JobAttemptID: "attempt"}
	owner := seam.HostProcessIdentity{MachineID: "machine", PID: 7, CreationToken: "token"}
	at := time.Now().UTC()
	b := body{Record: seam.JobRecord{JobTarget: target, JobStartIntent: seam.JobStartIntent{Owner: owner}, ReceiptID: "receipt", State: seam.JobRunning, CreatedAt: at, UpdatedAt: at},
		Waiter: &seam.JobWaiter{JobWaiterTarget: seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: target, WaiterID: "waiter"}},
			State: seam.JobWaiterTransferred, TransferCommandID: "transfer"}}
	if err := s.save(b); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Settle(context.Background(), target, owner, seam.JobSettlement{Outcome: seam.JobInterrupted, ReasonCode: "interrupted"}); err != nil {
		t.Fatal(err)
	}
	_, row, err := s.ReadForeground(context.Background(), target)
	if err != nil || row == nil {
		t.Fatalf("retained result = %+v, %v", row, err)
	}
	return target, *row
}

func TestOutboxUnreadableRowWarnsOnceAndRecovers(t *testing.T) {
	ctx := context.Background()
	s, logs := outboxIsolationFixture(t)
	unreadable, original := finishOutboxIsolationJob(t, s, "unreadable")
	_, healthy := finishOutboxIsolationJob(t, s, "healthy")
	saved, err := s.jobs.Read(string(unreadable.JobID))
	if err != nil {
		t.Fatal(err)
	}
	corrupt := saved
	corrupt.Body = []byte(`"temporarily unreadable job body"`)
	if err = s.jobs.Write(corrupt); err != nil {
		t.Fatal(err)
	}
	logs.Reset()
	for range 4 {
		rows, retry, err := s.QueuedJobResultsForDelivery(ctx, 4)
		if err != nil || !retry || len(rows) != 1 || rows[0].ResultID != healthy.ResultID {
			t.Fatalf("read error held a healthy sibling or lost retry: %v %t %v", rows, retry, err)
		}
	}
	if err = s.jobs.Write(saved); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		rows, retry, err := s.QueuedJobResultsForDelivery(ctx, 4)
		if err != nil || retry || len(rows) != 2 || rows[0].ResultID != original.ResultID {
			t.Fatalf("recovering the original did not end its retry: %v %t %v", rows, retry, err)
		}
	}
	out := logs.String()
	if strings.Count(out, "level=WARN msg=\"job result outbox row unreadable") != 1 ||
		!strings.Contains(out, "failures=3") || strings.Count(out, "level=INFO msg=\"job result outbox row recovered") != 1 ||
		strings.Contains(out, "level=ERROR") {
		t.Fatalf("unexpected streak levels: %s", out)
	}
}

func TestOutboxUnreadableRowWarnsAfterThirtySeconds(t *testing.T) {
	s, _ := outboxIsolationFixture(t)
	s.outboxOrder.reads = make(map[seam.OpaqueID]outboxReadStreak)
	at := time.Now()
	if level, _ := s.noteUnreadableOutboxRowLocked("elapsed", at); level != slog.LevelInfo {
		t.Fatal(level)
	}
	if level, n := s.noteUnreadableOutboxRowLocked("elapsed", at.Add(30*time.Second)); level != slog.LevelWarn || n != 2 {
		t.Fatalf("second failed read after 30 seconds: %v, %d", level, n)
	}
	if level, _ := s.noteUnreadableOutboxRowLocked("elapsed", at.Add(time.Minute)); level != slog.LevelInfo {
		t.Fatal(level)
	}
}
