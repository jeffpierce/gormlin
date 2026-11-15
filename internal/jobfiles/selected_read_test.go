package jobfiles

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestSelectedBaselineUnlockedReadDetectsPeerABA(t *testing.T) {
	for _, change := range []bool{false, true} {
		name := "unrelated"
		if change {
			name = "same-id-aba"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s := newFinalizationStore(t)
			if err := s.Write(Job{ID: "target", Kind: "dag", State: StateDone, Title: "original"}); err != nil {
				t.Fatal(err)
			}
			files, err := filestore.New(s.files.Root(), nil)
			if err != nil {
				t.Fatal(err)
			}
			peer := New(files, nil)
			defer peer.Close()
			lease, err := s.TryBeginOwnerOperation(ctx, "target")
			if err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := lease.TryRelease(); err != nil {
					t.Error(err)
				}
			}()
			entered, proceed := make(chan struct{}), make(chan struct{})
			type result struct {
				baseline *BaselineWatch
				job      Job
				err      error
			}
			done := make(chan result, 1)
			read := func(id string) (Job, bool, error) {
				job, archived, err := s.readSelectedRetained(id)
				close(entered)
				<-proceed
				return job, archived, err
			}
			go func() {
				b, job, _, err := s.beginSelectedBaselineWithReader(ctx, "target", lease, read)
				done <- result{b, job, err}
			}()
			select {
			case <-entered:
			case <-time.After(5 * time.Second):
				t.Fatal("read did not enter")
			}
			defer func() {
				select {
				case <-proceed:
				default:
					close(proceed)
				}
			}()
			if err = peer.Write(Job{ID: "other", Kind: "dag", State: StateDone}); err != nil {
				t.Fatalf("unrelated write: %v", err)
			}
			if err = peer.Archive("target"); err == nil {
				t.Fatal("placement changed while lease held")
			}
			if change {
				before, _, err := peer.ReadRetained("target")
				if err != nil {
					t.Fatal(err)
				}
				next := before
				next.Title = "changed"
				if err = peer.Write(next); err != nil {
					t.Fatal(err)
				}
				if err = peer.Write(before); err != nil {
					t.Fatal(err)
				}
			}
			close(proceed)
			var got result
			select {
			case got = <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("read did not finish")
			}
			if change {
				if !errors.Is(got.err, ErrFinalizationChanged) || got.baseline != nil {
					t.Fatalf("ABA accepted: %+v", got)
				}
				return
			}
			if got.err != nil || got.baseline == nil || got.job.Title != "original" {
				t.Fatalf("selected read: %+v", got)
			}
			defer got.baseline.Close()
			guard, err := got.baseline.TryPublish(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err = guard.Commit(); err != nil {
				guard.Release()
				t.Fatal(err)
			}
			guard.Release()
		})
	}
}

func TestSelectedBaselineReadPanicReleasesWatch(t *testing.T) {
	s := newFinalizationStore(t)
	ctx := context.Background()
	lease, err := s.TryBeginOwnerOperation(ctx, "target")
	if err != nil {
		t.Fatal(err)
	}
	defer lease.TryRelease()
	func() {
		defer func() {
			if recover() == nil {
				t.Error("missing panic")
			}
		}()
		_, _, _, _ = s.beginSelectedBaselineWithReader(ctx, "target", lease, func(string) (Job, bool, error) { panic("read panic") })
	}()
	s.mu.Lock()
	count := s.baselineSelectedCount
	watches := len(s.finalization)
	s.mu.Unlock()
	if count != 0 || watches != 0 {
		t.Fatalf("panic leaked watch: %d %d", count, watches)
	}
}
