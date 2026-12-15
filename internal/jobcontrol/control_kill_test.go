package jobcontrol

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// scriptedProcess answers each terminate request from a list; its group never exits.
type scriptedProcess struct {
	panicBoundaryProcess
	answers []error
	calls   atomic.Int32
	closed  error
}

func (p *scriptedProcess) Terminate(context.Context) error {
	n := int(p.calls.Add(1)) - 1
	if n < len(p.answers) {
		return p.answers[n]
	}
	return nil
}

func (p *scriptedProcess) Close() error { return p.closed }

// A stop whose first terminate request was unconfirmed is not the last request: the next
// stop sends it again, succeeds, and the earlier unknown is cleared.
func TestStopAfterUnconfirmedTerminateSendsAgainAndSucceeds(t *testing.T) {
	store := &gatedStore{entered: make(chan struct{}, 8), release: make(chan struct{})}
	close(store.release)
	a, _, target := cancelRig(store)
	e := a.live[target]
	p := &scriptedProcess{answers: []error{unconfirmedTerminationError{}, unconfirmedTerminationError{}}}
	e.process = p

	first, err := a.Cancel(context.Background(), stopper(target, "one"))
	if err != nil || first.Disposition != seam.JobCancelStopping {
		t.Fatalf("first stop %+v: %v", first, err)
	}
	a.controls.Wait() // the worker after the record sends once more; that one is unconfirmed too
	if got := p.calls.Load(); got != 2 {
		t.Fatalf("terminate requests after the first stop = %d, want 2 (kill, then the worker's follow-up)", got)
	}
	e.terminationEvidenceMu.Lock()
	outstanding := len(e.terminationUnconfirmed)
	e.terminationEvidenceMu.Unlock()
	if outstanding == 0 {
		t.Fatal("the unconfirmed request left no evidence")
	}

	again, err := a.Cancel(context.Background(), stopper(target, "two"))
	if err != nil || again.Disposition != seam.JobCancelAlreadyStopping {
		t.Fatalf("repeat stop %+v: %v (want success, already_stopping)", again, err)
	}
	a.controls.Wait()
	if got := p.calls.Load(); got != 3 {
		t.Fatalf("terminate requests = %d, want 3: the repeat stop sends again after an unconfirmed request", got)
	}
	e.terminationEvidenceMu.Lock()
	outstanding = len(e.terminationUnconfirmed)
	e.terminationEvidenceMu.Unlock()
	if outstanding != 0 {
		t.Fatalf("a confirmed request left %d unconfirmed entries", outstanding)
	}
}

// A request that failed outright is retried by the next stop too, and a panic is reported as
// unconfirmed without keeping later stops from sending.
func TestStopRetriesFailedAndPanickedTerminate(t *testing.T) {
	for name, first := range map[string]error{"failed": errors.New("access denied"), "unconfirmed": unconfirmedTerminationError{}} {
		store := &gatedStore{entered: make(chan struct{}, 8), release: make(chan struct{})}
		close(store.release)
		a, _, target := cancelRig(store)
		e := a.live[target]
		p := &scriptedProcess{answers: []error{first}}
		e.process = p
		if got, _ := a.killFirst(e, "one"); got != termFailed && got != termUnconfirmed {
			t.Fatalf("%s: first request = %v", name, got)
		}
		if got, _ := a.killFirst(e, "two"); got != termRequested {
			t.Fatalf("%s: repeat request = %v, want terminate_requested", name, got)
		}
		if p.calls.Load() != 2 {
			t.Fatalf("%s: terminate requests = %d, want 2", name, p.calls.Load())
		}
	}
}
