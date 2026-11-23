package joblifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type placementReentrySink struct {
	svc  *Service
	jobs *jobfiles.Store
	done chan error
}

func (s *placementReentrySink) Changed(_ seam.StateTopic, _ string, _ int64) {
	finish, err := s.jobs.BeginOwnerOperation(context.Background(), "child")
	if finish != nil {
		finish()
	}
	if err == nil {
		err = s.svc.Register("reentrant-fixture", Uncached{})
	}
	s.done <- err
}

type placementOwnerFixture struct {
	jobs    *jobfiles.Store
	entered chan struct{}
	release chan struct{}
	notify  chan error
	fail    bool
}

func (f *placementOwnerFixture) JobDropped(id string, _ bool) error {
	return errors.New("unexpected non-deferred drop")
}
func (f *placementOwnerFixture) JobRestored(jobfiles.Job) error { return nil }
func (f *placementOwnerFixture) JobDroppedDeferred(id string, _ bool) (func(), error) {
	if f.entered != nil {
		close(f.entered)
		<-f.release
	}
	if f.fail {
		return nil, errors.New("synthetic owner reconciliation failure")
	}
	return func() {
		finish, err := f.jobs.BeginOwnerOperation(context.Background(), id)
		if finish != nil {
			finish()
		}
		f.notify <- err
	}, nil
}

func placementFixture(t *testing.T) (*Service, *jobfiles.Store, *placementOwnerFixture) {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err = jobs.Write(jobfiles.Job{ID: "child", Kind: "child", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	owner := &placementOwnerFixture{jobs: jobs, notify: make(chan error, 4)}
	if err = svc.Register("child", owner); err != nil {
		t.Fatal(err)
	}
	return svc, jobs, owner
}

func TestPlacementExcludesOwnerThroughProjectionAndNotifiesAfterRelease(t *testing.T) {
	svc, jobs, owner := placementFixture(t)
	finish, err := jobs.BeginOwnerOperation(context.Background(), "child")
	if err != nil {
		t.Fatal(err)
	}
	if err = svc.Archive("child", "fixture"); err == nil {
		t.Fatal("archive passed active owner")
	}
	finish()
	sink := &placementReentrySink{svc: svc, jobs: jobs, done: make(chan error, 1)}
	jobs.SetStateChangeSink(sink)
	owner.entered, owner.release = make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() { done <- svc.Archive("child", "fixture") }()
	select {
	case <-owner.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("owner reconciliation did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Millisecond)
	defer cancel()
	if _, err = jobs.BeginOwnerOperation(ctx, "child"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancelled owner: %v", err)
	}
	other, err := jobs.BeginOwnerOperation(context.Background(), "unrelated")
	if err != nil {
		t.Fatalf("unrelated owner blocked: %v", err)
	}
	other()
	waiter := make(chan error, 1)
	go func() {
		f, e := jobs.BeginOwnerOperation(context.Background(), "child")
		if f != nil {
			f()
		}
		waiter <- e
	}()
	select {
	case <-waiter:
		t.Fatal("owner passed before projection update")
	default:
	}
	close(owner.release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	if err = <-waiter; err != nil {
		t.Fatalf("waiting owner did not resume: %v", err)
	}
	if err = <-owner.notify; err != nil {
		t.Fatalf("deferred notification could not reenter: %v", err)
	}
	if err = <-sink.done; err != nil {
		t.Fatalf("jobfile notification could not reenter: %v", err)
	}
}

// A placement whose owner projection failed is reported to its caller, and holds nobody: owners and delete checks proceed, and a repeat of the placement finishes it.
func TestFailedPlacementProjectionDoesNotHoldOwners(t *testing.T) {
	svc, jobs, owner := placementFixture(t)
	owner.fail = true
	if err := svc.Archive("child", "fixture"); err == nil {
		t.Fatal("failed owner reconciliation reported success")
	}
	finish, err := jobs.BeginOwnerOperation(context.Background(), "child")
	if err != nil {
		t.Fatalf("a failed projection held an owner: %v", err)
	}
	finish()
	verify, err := jobs.BeginDeleteVerification("child")
	if err != nil {
		t.Fatalf("a failed projection held a delete check: %v", err)
	}
	verify.Cancel()
	owner.fail = false
	if err := svc.Archive("child", "fixture"); err != nil {
		t.Fatalf("archive retry: %v", err)
	}
	if err := <-owner.notify; err != nil {
		t.Fatal(err)
	}
	finish, err = jobs.BeginOwnerOperation(context.Background(), "child")
	if err != nil {
		t.Fatalf("owner held after the retry: %v", err)
	}
	finish()
}
