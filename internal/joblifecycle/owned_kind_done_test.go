package joblifecycle

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Done promises that the registration is closed. A caller that sees it and
// asks again must hear "closed", not "busy", however the process-wide drain
// worker and the service lock happen to be scheduled.
func TestOwnedKindClosedRegistrationReportsClosedAfterDone(t *testing.T) {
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
	principal := func(jobfiles.Job) (seam.OpaqueID, error) { return "principal", nil }
	guard := func(context.Context, jobfiles.Job) error { return nil }
	for i := 0; i < 2000; i++ {
		owner := &kindFenceOwner{service: svc, entered: make(chan struct{}), release: make(chan struct{})}
		reg, err := svc.RegisterOwnedKind("fixture", owner, principal, guard)
		if err != nil {
			t.Fatalf("round %d: register: %v", i, err)
		}
		owner.registration = reg
		reg.Transfer()
		select {
		case <-reg.Done():
		case <-time.After(5 * time.Second):
			t.Fatalf("round %d: transferred owner did not drain", i)
		}
		if err := reg.TryClose(); err != nil {
			t.Fatalf("round %d: close after Done: %v", i, err)
		}
	}
}

// A registration that is already closed answers from its own state; an
// unrelated holder of the service lock doesn't make it look busy.
func TestOwnedKindClosedRegistrationIgnoresServiceLock(t *testing.T) {
	svc, _, _, reg := kindFenceFixture(t)
	if err := reg.TryClose(); err != nil {
		t.Fatal(err)
	}
	svc.mu.Lock()
	err := reg.TryClose()
	svc.mu.Unlock()
	if err != nil {
		t.Fatalf("closed registration reported %v while the service lock was held elsewhere", err)
	}
}

// Once Done has closed, every caller hears "closed", even while another
// caller of TryClose holds the registration's own lock.
func TestOwnedKindClosedRegistrationIgnoresAConcurrentCloser(t *testing.T) {
	_, _, _, reg := kindFenceFixture(t)
	if err := reg.TryClose(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-reg.Done():
	default:
		t.Fatal("Done is not closed after a successful close")
	}
	reg.mu.Lock() // another caller of TryClose, mid-call
	err := reg.TryClose()
	reg.mu.Unlock()
	if err != nil {
		t.Fatalf("closed registration reported %v while a concurrent closer held its lock", err)
	}
}
