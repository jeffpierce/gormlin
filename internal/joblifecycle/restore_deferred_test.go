package joblifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

type deferredRestoreFixture struct {
	service  *Service
	fail     bool
	notified chan error
}

func (o *deferredRestoreFixture) JobDropped(string, bool) error                   { return nil }
func (o *deferredRestoreFixture) JobDroppedDeferred(string, bool) (func(), error) { return nil, nil }
func (o *deferredRestoreFixture) JobRestored(jobfiles.Job) error {
	return errors.New("unexpected non-deferred restore")
}
func (o *deferredRestoreFixture) JobRestoredDeferred(jobfiles.Job) (func(), error) {
	notify := func() {
		o.notified <- o.service.RegisterDeleteGuard("restore-probe", func(context.Context, jobfiles.Job) error { return nil })
	}
	if o.fail {
		return notify, errors.New("fixture restore failure")
	}
	return notify, nil
}

func TestDeferredRestoreNotifiesAfterOwnerFailure(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err = jobs.Write(jobfiles.Job{ID: "restore", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	owner := &deferredRestoreFixture{service: svc, fail: true, notified: make(chan error, 2)}
	if err = svc.Register("fixture", owner); err != nil {
		t.Fatal(err)
	}
	if err = svc.Archive("restore", "fixture"); err != nil {
		t.Fatal(err)
	}
	run := func() error {
		done := make(chan error, 1)
		go func() { done <- svc.Unarchive("restore", "fixture") }()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("reentrant restore callback blocked")
			return nil
		}
	}
	if err = run(); err == nil {
		t.Fatal("owner failure was lost")
	}
	if err = <-owner.notified; err != nil {
		t.Fatal(err)
	}
	if _, archived, err := jobs.ReadRetained("restore"); err != nil || archived {
		t.Fatalf("moved file not preserved: archived=%v err=%v", archived, err)
	}
	owner.fail = false
	if err = run(); err != nil {
		t.Fatalf("restore retry: %v", err)
	}
	if err = <-owner.notified; err != nil {
		t.Fatal(err)
	}
}

type deferredDeleteFixture struct {
	service  *Service
	fail     bool
	notified chan error
}

func (o *deferredDeleteFixture) JobRestored(jobfiles.Job) error { return nil }
func (o *deferredDeleteFixture) JobDropped(string, bool) error {
	return errors.New("unexpected non-deferred drop")
}
func (o *deferredDeleteFixture) JobDroppedDeferred(string, bool) (func(), error) {
	notify := func() {
		o.notified <- o.service.RegisterDeleteGuard("delete-probe", func(context.Context, jobfiles.Job) error { return nil })
	}
	if o.fail {
		return notify, errors.New("fixture drop failure")
	}
	return notify, nil
}

func TestDeferredDeleteNotifiesAndRetainsOwnerRetry(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err = jobs.Write(jobfiles.Job{ID: "delete", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	owner := &deferredDeleteFixture{service: svc, fail: true, notified: make(chan error, 2)}
	if err = svc.Register("fixture", owner); err != nil {
		t.Fatal(err)
	}
	if err = svc.RegisterDeleteGuard("fixture", func(context.Context, jobfiles.Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	run := func() error {
		done := make(chan error, 1)
		go func() { done <- svc.Delete("delete", "fixture") }()
		select {
		case err := <-done:
			return err
		case <-time.After(5 * time.Second):
			t.Fatal("reentrant drop callback blocked")
			return nil
		}
	}
	if err = run(); err == nil {
		t.Fatal("owner failure was lost")
	}
	if err = <-owner.notified; err != nil {
		t.Fatal(err)
	}
	if _, _, err := jobs.ReadRetained("delete"); !jobfiles.IsMissing(err) {
		t.Fatalf("deleted envelope unexpectedly present: %v", err)
	}
	owner.fail = false
	if err = run(); err != nil {
		t.Fatalf("owner reconciliation retry: %v", err)
	}
	if err = <-owner.notified; err != nil {
		t.Fatal(err)
	}
}
