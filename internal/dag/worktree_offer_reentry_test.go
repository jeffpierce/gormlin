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
	"github.com/jeffpierce/gormlin/internal/seam"
)

type reenterWorktreeOfferer struct {
	call func(context.Context, seam.WorktreeOffer)
	err  error
}

func (o reenterWorktreeOfferer) OfferWorktree(ctx context.Context, offer seam.WorktreeOffer) (seam.OpaqueID, error) {
	o.call(ctx, offer)
	if o.err != nil {
		return "", o.err
	}
	return "proposal", nil
}

type offerStateProbe struct {
	store  *Store
	once   atomic.Bool
	result chan error
}

func (p *offerStateProbe) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic == seam.StateTopicJobs && p.once.CompareAndSwap(false, true) {
		p.result <- p.store.offerFinishedWorktrees(context.Background(), "missing")
	}
}

func TestWorktreeOfferCallbackReentryAndNotification(t *testing.T) {
	for _, mode := range []string{"commit", "error", "panic"} {
		t.Run(mode, func(t *testing.T) {
			h, err := homestest.Open(t, t.TempDir(), nil)
			if err != nil {
				t.Fatal(err)
			}
			s := &Store{homes: h, log: slog.Default()}
			task := &taskDoc{ID: "task", Key: "task", Current: "attempt", Attempts: []*attemptDoc{{ID: "attempt", State: "completed", Admission: &seam.ChildAdmission{}, Worktree: &worktreeDoc{State: "active", Branch: "branch", Path: t.TempDir()}}}}
			run := &runDoc{RunID: "run", Principal: "principal", State: "running", CreatedAt: now(), WorktreeBase: &gitworktree.Base{Repo: t.TempDir(), Commit: "base"}, Tasks: []*taskDoc{task}}
			if err = s.insert(run); err != nil {
				t.Fatal(err)
			}
			probe := &offerStateProbe{store: s, result: make(chan error, 1)}
			h.Jobs.SetStateChangeSink(probe)
			seen := make(chan error, 3)
			var offerErr error
			if mode == "error" {
				offerErr = errors.New("synthetic offer failure")
			}
			s.offerer = reenterWorktreeOfferer{err: offerErr, call: func(ctx context.Context, offer seam.WorktreeOffer) {
				seen <- s.offerFinishedWorktrees(ctx, offer.RunID)
				seen <- s.offerFinishedWorktrees(ctx, "another-run")
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				seen <- s.offerFinishedWorktrees(cancelled, offer.RunID)
				if mode == "panic" {
					panic("offer callback")
				}
			}}
			done := make(chan any, 1)
			go func() {
				defer func() {
					if p := recover(); p != nil {
						done <- p
					}
				}()
				done <- s.offerFinishedWorktrees(context.Background(), run.RunID)
			}()
			for i := 0; i < 3; i++ {
				select {
				case e := <-seen:
					var typed seam.TypedError
					if i < 2 && (!errors.As(e, &typed) || typed.UnderlyingCause.Type != "worktree_offer_busy") {
						t.Fatalf("nested offer %d: %v", i, e)
					}
					if i == 2 && !errors.Is(e, context.Canceled) {
						t.Fatalf("cancelled offer: %v", e)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("nested offer blocked")
				}
			}
			select {
			case got := <-done:
				if mode == "panic" && got != "offer callback" {
					t.Fatalf("panic: %v", got)
				}
				if mode != "panic" && got != nil {
					t.Fatalf("offer: %v", got)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("offer blocked")
			}
			if !s.offering.TryLock() {
				t.Fatal("offering lock retained")
			}
			s.offering.Unlock()
			if mode != "panic" {
				select {
				case e := <-probe.result:
					var typed seam.TypedError
					if !errors.As(e, &typed) || typed.UnderlyingCause.Type == "worktree_offer_busy" {
						t.Fatalf("observer reentry: %v", e)
					}
				case <-time.After(5 * time.Second):
					t.Fatal("observer did not reenter after offer")
				}
			}
			if err = s.read(run.RunID, func(saved *runDoc) error {
				wt := saved.task(task.ID).Attempts[0].Worktree
				if mode == "panic" && wt.State != "active" {
					t.Fatalf("panic changed worktree: %+v", wt)
				}
				if mode == "commit" && (wt.State != "offered" || wt.ProposalID != "proposal") {
					t.Fatalf("offer not saved: %+v", wt)
				}
				if mode == "error" && (wt.State != "offer_failed" || wt.Error != "synthetic offer failure") {
					t.Fatalf("offer failure not saved: %+v", wt)
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-s.BeginWorktreeOfferDrain():
			case <-time.After(5 * time.Second):
				t.Fatal("completed or panicking offer retained its Jobs use")
			}
			if err = h.Close(); err != nil {
				t.Fatalf("offer retained Jobs after drain: %v", err)
			}
		})
	}
}
