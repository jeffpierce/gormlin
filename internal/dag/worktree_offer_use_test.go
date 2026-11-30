package dag

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestWorktreeOfferDrainRetainsOriginalJobs(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	s := &Store{homes: h, log: slog.Default()}
	task := &taskDoc{ID: "task", Key: "task", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed", Admission: &seam.ChildAdmission{}, Worktree: &worktreeDoc{State: "active", Branch: "branch", Path: t.TempDir()}}}}
	run := &runDoc{RunID: "run", Principal: "principal", State: "running", CreatedAt: now(), WorktreeBase: &gitworktree.Base{Repo: t.TempDir(), Commit: "base"}, Tasks: []*taskDoc{task}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	s.offerer = reenterWorktreeOfferer{call: func(context.Context, seam.WorktreeOffer) { close(entered); <-release }}
	result := make(chan error, 1)
	go func() { result <- s.offerFinishedWorktrees(context.Background(), run.RunID) }()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("the real offer did not enter")
	}
	done := s.BeginWorktreeOfferDrain()
	if err = h.Jobs.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("entered offer did not retain its original Jobs wrapper: %v", err)
	}
	select {
	case <-done:
		t.Fatal("offer drain finished while the effect was active")
	default:
	}
	close(release)
	if err = <-result; err != nil {
		t.Fatalf("original offer failed: %v", err)
	}
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("offer did not release its Jobs use")
	}
	var typed seam.TypedError
	if err = s.offerFinishedWorktrees(context.Background(), run.RunID); !errors.As(err, &typed) || typed.UnderlyingCause.Type != "worktree_offer_closing" {
		t.Fatalf("new offer was not refused after drain: %v", err)
	}
	if err = h.Jobs.Close(); err != nil {
		t.Fatalf("Jobs use remained after completed drain: %v", err)
	}
}

type offerRetryLease struct {
	tries atomic.Int32
	ready atomic.Bool
}

func (l *offerRetryLease) TryRelease() error {
	if l.tries.Add(1) == 1 {
		panic("synthetic release panic")
	}
	if !l.ready.Load() {
		return jobfiles.ErrFinalizationBusy
	}
	return nil
}

func TestWorktreeOfferReleasePanicAndBusyRetainDrain(t *testing.T) {
	s := &Store{}
	use, err := s.worktreeOfferUses.begin("worktree_offer_closing", "closing")
	if err != nil {
		t.Fatal(err)
	}
	lease := &offerRetryLease{}
	use.lease = lease
	t.Cleanup(func() { lease.ready.Store(true); queueDeletionGuardRetry(&s.worktreeOfferUses) })
	s.offering.Lock()
	_, notices := beginAdmissionNotices(context.Background())
	observed := make(chan bool, 1)
	notices.rows = append(notices.rows, func() {
		unlocked := s.offering.TryLock()
		if unlocked {
			s.offering.Unlock()
		}
		observed <- unlocked
	})
	s.releaseOffering(notices, &use)
	if !<-observed {
		t.Fatal("observer ran while the offering lock was held")
	}
	done := s.BeginWorktreeOfferDrain()
	select {
	case <-done:
		t.Fatal("drain completed with the original release still busy")
	default:
	}
	lease.ready.Store(true)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("original release did not finish after panic and busy")
	}
	if lease.tries.Load() < 2 {
		t.Fatal("original release was not retried")
	}
}

type offerDrainObserver struct {
	store *Store
	done  chan bool
}

func (o *offerDrainObserver) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic != seam.StateTopicJobs {
		return
	}
	select {
	case <-o.store.BeginWorktreeOfferDrain():
		o.done <- true
	case <-time.After(5 * time.Second):
		o.done <- false
	}
}

func TestWorktreeOfferReleasesUseBeforeObserver(t *testing.T) {
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	s := &Store{homes: h, log: slog.Default()}
	task := &taskDoc{ID: "task", Key: "task", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed", Admission: &seam.ChildAdmission{}, Worktree: &worktreeDoc{State: "active", Branch: "branch", Path: t.TempDir()}}}}
	run := &runDoc{RunID: "run", Principal: "principal", State: "running", CreatedAt: now(), WorktreeBase: &gitworktree.Base{Repo: t.TempDir(), Commit: "base"}, Tasks: []*taskDoc{task}}
	if err = s.insert(run); err != nil {
		t.Fatal(err)
	}
	s.offerer = reenterWorktreeOfferer{call: func(context.Context, seam.WorktreeOffer) {}}
	observer := &offerDrainObserver{store: s, done: make(chan bool, 1)}
	h.Jobs.SetStateChangeSink(observer)
	if err = s.offerFinishedWorktrees(context.Background(), run.RunID); err != nil {
		t.Fatal(err)
	}
	if !<-observer.done {
		t.Fatal("observer waited for the offer calling it")
	}
}
