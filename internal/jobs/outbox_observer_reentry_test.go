package jobs

import (
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func observerFixture(t *testing.T) (*Store, *homes.Homes) {
	t.Helper()
	log := slog.New(slog.NewTextHandler(io.Discard, nil))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	return NewStore(h, log), h
}

func observerJob(terminal bool) body {
	target := seam.JobTarget{JobID: "observer-job", JobAttemptID: "attempt"}
	record := seam.JobRecord{JobTarget: target, ReceiptID: "receipt", CreatedAt: time.Now().UTC()}
	if !terminal {
		return body{Record: record}
	}
	record.State, record.Outcome = seam.JobTerminal, seam.JobInterrupted
	return body{Record: record, Waiter: &seam.JobWaiter{
		JobWaiterTarget: seam.JobWaiterTarget{JobWaiterIdentity: seam.JobWaiterIdentity{JobTarget: target, WaiterID: "waiter"}},
		State:           seam.JobWaiterTerminal, TransferCommandID: "transfer",
		JobForegroundIntent: seam.JobForegroundIntent{Parent: seam.JobParent{Conversation: seam.ConversationCoordinate{ConversationID: "parent"}}},
	}}
}

func queuedJobs(s *Store) map[seam.OpaqueID]int {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[seam.OpaqueID]int{}
	for _, row := range s.outbox {
		out[row.Result.Source.JobID]++
	}
	return out
}

func observerFinish(t *testing.T, fn func() error) {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- fn() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("observer operation blocked")
	}
}

// A nonterminal job's save queues no result: only a finished job with a transferred waiter owes one.
func TestNonterminalSaveQueuesNothing(t *testing.T) {
	s, _ := observerFixture(t)
	if err := s.save(observerJob(false)); err != nil {
		t.Fatal(err)
	}
	if q := queuedJobs(s); len(q) != 0 {
		t.Fatalf("nonterminal save queued %v", q)
	}
}
