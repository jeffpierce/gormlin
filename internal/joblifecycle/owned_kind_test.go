package joblifecycle

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type kindFenceOwner struct {
	registration     *KindRegistration
	service          *Service
	entered, release chan struct{}
	fail             bool
	panicCallback    bool
}

func (*kindFenceOwner) JobDropped(string, bool) error                    { return nil }
func (*kindFenceOwner) JobRestored(jobfiles.Job) error                   { return nil }
func (*kindFenceOwner) JobRestoredDeferred(jobfiles.Job) (func(), error) { return nil, nil }
func (o *kindFenceOwner) JobDroppedDeferred(string, bool) (func(), error) {
	if !o.service.mu.TryLock() {
		panic("owner callback held service lock")
	}
	o.service.mu.Unlock()
	if o.fail {
		return nil, errors.New("owner reconciliation failed")
	}
	return func() {
		if o.panicCallback {
			panic("injected deferred callback panic")
		}
		if !errors.Is(o.registration.TryClose(), ErrKindRegistrationBusy) {
			panic("reentrant close did not hold")
		}
		close(o.entered)
		<-o.release
	}, nil
}

func TestOwnedKindDrainRetainsCallbackPanicScope(t *testing.T) {
	svc, jobs, owner, reg := kindFenceFixture(t)
	owner.panicCallback = true
	if err := jobs.Write(jobfiles.Job{ID: "one", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	func() {
		defer func() {
			if recover() == nil {
				t.Error("missing callback panic")
			}
		}()
		_ = svc.Archive("one", "test")
	}()
	reg.Transfer()
	if err := reg.TryClose(); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("panic scope was lost: %v", err)
	}
	if err := jobs.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("panic scope lost wrapper hold: %v", err)
	}
	select {
	case <-reg.Done():
		t.Fatal("panic scope reported drained")
	default:
	}
	// Fixture teardown explicitly releases its synthetic unresolved scope.
	svc.mu.Lock()
	delete(reg.pending, "one")
	svc.mu.Unlock()
	signalKindDrain()
	select {
	case <-reg.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("fixture scope did not drain")
	}
}
func kindFenceFixture(t *testing.T) (*Service, *jobfiles.Store, *kindFenceOwner, *KindRegistration) {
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
	owner := &kindFenceOwner{service: svc, entered: make(chan struct{}), release: make(chan struct{})}
	reg, err := svc.RegisterOwnedKind("fixture", owner, func(jobfiles.Job) (seam.OpaqueID, error) { return "principal", nil }, func(context.Context, jobfiles.Job) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	owner.registration = reg
	return svc, jobs, owner, reg
}
func TestOwnedKindDrainCoversDeferredCallbackAndRejectsNewWork(t *testing.T) {
	svc, jobs, owner, reg := kindFenceFixture(t)
	for _, id := range []string{"one", "two"} {
		if err := jobs.Write(jobfiles.Job{ID: id, Kind: "fixture", State: jobfiles.StateDone}); err != nil {
			t.Fatal(err)
		}
	}
	done := make(chan error, 1)
	go func() { done <- svc.Archive("one", "test") }()
	select {
	case <-owner.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("callback not entered")
	}
	if err := reg.TryClose(); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("active close: %v", err)
	}
	reg.Transfer()
	select {
	case <-reg.Done():
		t.Fatal("handoff reported drained while callback active")
	default:
	}
	if err := jobs.Close(); !errors.Is(err, jobfiles.ErrStoreBusy) {
		t.Fatalf("wrapper was not held: %v", err)
	}
	if err := svc.Archive("two", "test"); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("new work admitted: %v", err)
	}
	_, archived, err := jobs.ReadRetained("two")
	if err != nil || archived {
		t.Fatalf("new work changed placement: %v %v", archived, err)
	}
	close(owner.release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-reg.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("transferred owner did not drain")
	}
	if err := reg.TryClose(); err != nil {
		t.Fatal(err)
	}
}
func TestOwnedKindDrainPreservesFailedPlacementForExactRetry(t *testing.T) {
	svc, jobs, owner, reg := kindFenceFixture(t)
	owner.fail = true
	if err := jobs.Write(jobfiles.Job{ID: "one", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	if err := svc.Archive("one", "test"); err == nil {
		t.Fatal("missing owner failure")
	}
	if err := reg.TryClose(); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("forgot pending owner: %v", err)
	}
	if err := svc.Unarchive("one", "test"); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("changed action admitted: %v", err)
	}
	if err := svc.Archive("one", "other"); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("changed actor admitted: %v", err)
	}
	owner.fail = false
	close(owner.release)
	if err := svc.Archive("one", "test"); err != nil {
		t.Fatal(err)
	}
	if err := reg.TryClose(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnedKindDrainCoversArchivePrincipalSnapshot(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	defer jobs.Close()
	if err = jobs.Write(jobfiles.Job{ID: "one", Kind: "fixture", State: jobfiles.StateDone, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	if err = jobs.Archive("one"); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	owner := &kindFenceOwner{service: svc, entered: make(chan struct{}), release: make(chan struct{})}
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	reg, err := svc.RegisterOwnedKind("fixture", owner, func(jobfiles.Job) (seam.OpaqueID, error) {
		once.Do(func() { close(entered) })
		<-release
		return "principal", nil
	}, func(context.Context, jobfiles.Job) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	owner.registration = reg
	done := make(chan error, 1)
	go func() {
		_, err := svc.ListArchivedPage(context.Background(), "principal", seam.ArchivedJobPageRequest{Limit: 10})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("principal callback not entered")
	}
	if err = reg.TryClose(); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("snapshot did not hold owner: %v", err)
	}
	reg.Transfer()
	select {
	case <-reg.Done():
		t.Fatal("closed before principal returned")
	default:
	}
	close(release)
	if err = <-done; !errors.Is(err, jobfiles.ErrArchiveChanged) {
		t.Fatalf("closing did not invalidate page: %v", err)
	}
	select {
	case <-reg.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("snapshot handoff did not drain")
	}
}

func TestOwnedKindDrainCoversDeleteGuardAndNotification(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	defer jobs.Close()
	if err = jobs.Write(jobfiles.Job{ID: "one", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	owner := &kindFenceOwner{service: svc, entered: make(chan struct{}), release: make(chan struct{})}
	guardEntered, guardRelease := make(chan struct{}), make(chan struct{})
	reg, err := svc.RegisterOwnedKind("fixture", owner, func(jobfiles.Job) (seam.OpaqueID, error) { return "principal", nil }, func(context.Context, jobfiles.Job) error {
		if !svc.mu.TryLock() {
			panic("guard held service mutex")
		}
		svc.mu.Unlock()
		close(guardEntered)
		<-guardRelease
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	owner.registration = reg
	done := make(chan error, 1)
	go func() { done <- svc.Delete("one", "test") }()
	select {
	case <-guardEntered:
	case <-time.After(5 * time.Second):
		t.Fatal("guard not entered")
	}
	if err = reg.TryClose(); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("guard not held: %v", err)
	}
	reg.Transfer()
	close(guardRelease)
	select {
	case <-owner.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("notification not entered")
	}
	select {
	case <-reg.Done():
		t.Fatal("detached before notification")
	default:
	}
	close(owner.release)
	if err = <-done; err != nil {
		t.Fatal(err)
	}
	select {
	case <-reg.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("delete owner did not drain")
	}
}

func TestOwnedKindDuplicateRegistrationDoesNotLeakWrapper(t *testing.T) {
	svc, jobs, owner, reg := kindFenceFixture(t)
	if _, err := svc.RegisterOwnedKind("fixture", owner, func(jobfiles.Job) (seam.OpaqueID, error) { return "principal", nil }, func(context.Context, jobfiles.Job) error { return nil }); err == nil {
		t.Fatal("duplicate registration accepted")
	}
	if err := reg.TryClose(); err != nil {
		t.Fatal(err)
	}
	if err := jobs.Close(); err != nil {
		t.Fatalf("rollback leaked wrapper use: %v", err)
	}
}

func TestOwnedKindGuardPanicRetainsPrewriteScope(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	defer jobs.Close()
	if err = jobs.Write(jobfiles.Job{ID: "one", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	owner := &kindFenceOwner{service: svc, entered: make(chan struct{}), release: make(chan struct{})}
	reg, err := svc.RegisterOwnedKind("fixture", owner, func(jobfiles.Job) (seam.OpaqueID, error) { return "principal", nil }, func(context.Context, jobfiles.Job) error { panic("guard panic") })
	if err != nil {
		t.Fatal(err)
	}
	owner.registration = reg
	func() {
		defer func() {
			if recover() == nil {
				t.Error("missing guard panic")
			}
		}()
		_ = svc.Delete("one", "test")
	}()
	if err = reg.TryClose(); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("guard panic scope lost: %v", err)
	}
	if _, _, err = jobs.ReadRetained("one"); err != nil {
		t.Fatalf("prewrite evidence lost: %v", err)
	}
	svc.mu.Lock()
	delete(reg.pending, "one")
	svc.mu.Unlock()
	if err = reg.TryClose(); err != nil {
		t.Fatal(err)
	}
}

func TestOwnedKindTransferImmediatelyRejectsNewWork(t *testing.T) {
	svc, jobs, _, reg := kindFenceFixture(t)
	if err := jobs.Write(jobfiles.Job{ID: "new", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	use, err := svc.enterOwnedKindLocked("fixture", "active", "archive\x00test")
	if err != nil {
		svc.mu.Unlock()
		t.Fatal(err)
	}
	reg.Transfer()
	svc.mu.Unlock()
	if err = svc.Archive("new", "test"); !errors.Is(err, ErrKindRegistrationBusy) {
		t.Fatalf("transfer admitted new action: %v", err)
	}
	use.completeUse("active", "archive\x00test", false)
	select {
	case <-reg.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("transferred owner did not drain")
	}
}

func TestOwnedKindIntoSlotClearsOnDuplicate(t *testing.T) {
	svc, jobs, owner, reg := kindFenceFixture(t)
	var slot *KindRegistration
	err := svc.RegisterOwnedKindInto("fixture", owner, func(jobfiles.Job) (seam.OpaqueID, error) { return "principal", nil }, func(context.Context, jobfiles.Job) error { return nil }, &slot)
	if err == nil || slot != nil {
		t.Fatalf("duplicate left a token: %v %v", slot, err)
	}
	if err = reg.TryClose(); err != nil {
		t.Fatal(err)
	}
	if err = jobs.Close(); err != nil {
		t.Fatalf("duplicate leaked wrapper use: %v", err)
	}
}
