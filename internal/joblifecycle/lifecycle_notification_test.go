package joblifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

type scopeLifecycleFixture struct {
	svc                       *Service
	jobs                      *jobfiles.Store
	mu                        sync.Mutex
	deny, fail, panics        bool
	onReserve                 func()
	reserves, releases, marks int
	queue                     chan string
}

func (o *scopeLifecycleFixture) JobDropped(string, bool) error {
	return errors.New("unexpected synchronous drop")
}
func (o *scopeLifecycleFixture) JobRestored(jobfiles.Job) error {
	return errors.New("unexpected synchronous restore")
}
func (o *scopeLifecycleFixture) JobDroppedDeferred(string, bool) (func(), error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.panics {
		panic("synthetic owner panic")
	}
	if o.fail {
		return nil, errors.New("synthetic owner failure")
	}
	return nil, nil
}
func (o *scopeLifecycleFixture) JobRestoredDeferred(jobfiles.Job) (func(), error) { return nil, nil }
func (o *scopeLifecycleFixture) ReserveJobLifecycleNotification(job jobfiles.Job) (func(), func(), error) {
	o.mu.Lock()
	if o.deny {
		o.mu.Unlock()
		return nil, nil, errors.New("scope capacity busy")
	}
	o.reserves++
	hook := o.onReserve
	o.mu.Unlock()
	if hook != nil {
		hook()
	}
	var once sync.Once
	mark := func() {
		if !o.svc.mu.TryLock() {
			panic("scope mark under lifecycle lock")
		}
		o.svc.mu.Unlock()
		_ = o.jobs.RetainedStamp()
		o.mu.Lock()
		o.marks++
		o.mu.Unlock()
		select {
		case o.queue <- job.Title:
		default:
			panic("test scope queue overflow")
		}
	}
	release := func() {
		once.Do(func() {
			if !o.svc.mu.TryLock() {
				panic("scope release under lifecycle lock")
			}
			o.svc.mu.Unlock()
			o.mu.Lock()
			o.releases++
			o.mu.Unlock()
		})
	}
	return mark, release, nil
}
func scopeFixture(t *testing.T) (*Service, *jobfiles.Store, *scopeLifecycleFixture) {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	t.Cleanup(func() {
		if err := jobs.Close(); err != nil {
			t.Error(err)
		}
	})
	svc := New(jobs, nil)
	owner := &scopeLifecycleFixture{svc: svc, jobs: jobs, queue: make(chan string, 16)}
	if err = svc.Register("setup-fixture", owner); err != nil {
		t.Fatal(err)
	}
	if err = svc.RegisterDeleteGuard("setup-fixture", func(context.Context, jobfiles.Job) error { return nil }); err != nil {
		t.Fatal(err)
	}
	return svc, jobs, owner
}
func addScopeJob(t *testing.T, jobs *jobfiles.Store, id, scope string) {
	t.Helper()
	if err := jobs.Write(jobfiles.Job{ID: id, Kind: "setup-fixture", State: jobfiles.StateDone, Title: scope}); err != nil {
		t.Fatal(err)
	}
}

func TestLifecycleScopeReservationRefusalPrecedesMoveAndDelete(t *testing.T) {
	svc, jobs, owner := scopeFixture(t)
	addScopeJob(t, jobs, "a", "scope-a")
	addScopeJob(t, jobs, "b", "scope-b")
	owner.deny = true
	if err := svc.Archive("a", "fixture"); err == nil {
		t.Fatal("archive ignored capacity")
	}
	if _, archived, err := jobs.ReadRetained("a"); err != nil || archived {
		t.Fatalf("archive had effect: %v %v", archived, err)
	}
	if err := svc.Delete("b", "fixture"); err == nil {
		t.Fatal("delete ignored capacity")
	}
	if _, archived, err := jobs.ReadRetained("b"); err != nil || archived {
		t.Fatalf("delete had effect: %v %v", archived, err)
	}
}
func TestLifecycleScopeDeliverySurvivesBlockedSink(t *testing.T) {
	svc, jobs, owner := scopeFixture(t)
	addScopeJob(t, jobs, "a", "scope-a")
	addScopeJob(t, jobs, "b", "scope-b")
	blocked, unblock, delivered := make(chan struct{}), make(chan struct{}), make(chan string, 2)
	go func() {
		first := <-owner.queue
		close(blocked)
		<-unblock
		delivered <- first
		delivered <- (<-owner.queue)
	}()
	if err := svc.Archive("a", "fixture"); err != nil {
		t.Fatal(err)
	}
	select {
	case <-blocked:
	case <-time.After(3 * time.Second):
		t.Fatal("sink did not block")
	}
	done := make(chan error, 1)
	go func() { done <- svc.Delete("b", "fixture") }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("blocked sink stalled lifecycle")
	}
	close(unblock)
	got := map[string]bool{<-delivered: true, <-delivered: true}
	if !got["scope-a"] || !got["scope-b"] {
		t.Fatalf("wrong scopes: %v", got)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.reserves != 2 || owner.releases != 2 || owner.marks != 2 {
		t.Fatalf("reservation accounting: %d %d %d", owner.reserves, owner.releases, owner.marks)
	}
}
func TestLifecycleScopeRetainedAcrossFailedReconciliation(t *testing.T) {
	svc, jobs, owner := scopeFixture(t)
	addScopeJob(t, jobs, "a", "scope-a")
	owner.fail = true
	if err := svc.Archive("a", "fixture"); err == nil {
		t.Fatal("missing owner failure")
	}
	owner.mu.Lock()
	if owner.reserves != 1 || owner.marks != 1 || owner.releases != 0 {
		t.Fatalf("lost pending scope: %+v", owner)
	}
	owner.fail = false
	owner.mu.Unlock()
	if err := svc.Archive("a", "fixture"); err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.reserves != 1 || owner.marks != 2 || owner.releases != 1 {
		t.Fatalf("retry did not reuse scope: %d %d %d", owner.reserves, owner.marks, owner.releases)
	}
}
func TestLifecycleDeleteScopeRetainedAcrossFailedOwner(t *testing.T) {
	svc, jobs, owner := scopeFixture(t)
	addScopeJob(t, jobs, "a", "scope-a")
	owner.fail = true
	if err := svc.Delete("a", "fixture"); err == nil {
		t.Fatal("missing owner failure")
	}
	owner.mu.Lock()
	if owner.reserves != 1 || owner.marks != 1 || owner.releases != 0 {
		t.Fatalf("lost delete scope: %+v", owner)
	}
	owner.fail = false
	owner.mu.Unlock()
	if err := svc.Delete("a", "fixture"); err != nil {
		t.Fatal(err)
	}
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if owner.reserves != 1 || owner.marks != 2 || owner.releases != 1 {
		t.Fatalf("delete retry did not reuse scope: %d %d %d", owner.reserves, owner.marks, owner.releases)
	}
}
