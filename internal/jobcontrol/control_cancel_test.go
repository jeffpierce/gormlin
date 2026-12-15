package jobcontrol

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// recordingProcess reports each terminate request; its group never exits on its own.
type recordingProcess struct {
	panicBoundaryProcess
	terminated chan struct{}
	calls      atomic.Int32
}

func (p *recordingProcess) Terminate(context.Context) error {
	p.calls.Add(1)
	select {
	case p.terminated <- struct{}{}:
	default:
	}
	return nil
}

// gatedStore holds AdmitCancel until released, so a test can see what happened first.
type gatedStore struct {
	seam.JobRepository
	entered chan struct{}
	release chan struct{}
	err     error
}

func (s *gatedStore) AdmitCancel(_ context.Context, c seam.JobCancelCommand) (seam.JobCancelAdmission, error) {
	s.entered <- struct{}{}
	<-s.release
	if s.err != nil {
		return seam.JobCancelAdmission{}, s.err
	}
	job := seam.JobRecord{JobTarget: c.JobTarget, CancelRequested: true}
	return seam.JobCancelAdmission{Job: job, Disposition: seam.JobCancelStopping,
		Action: seam.JobAction{Receipt: seam.JobActionReceipt{JobTarget: c.JobTarget, CommandID: c.CommandID}, State: seam.JobActionAdmitted}}, nil
}

func (*gatedStore) SetAction(context.Context, seam.JobTarget, seam.OpaqueID, seam.HostProcessIdentity, seam.JobActionState, string) (seam.JobAction, error) {
	return seam.JobAction{}, nil
}

func cancelRig(store *gatedStore) (*Authority, *recordingProcess, seam.JobTarget) {
	target := seam.JobTarget{JobID: "job", JobAttemptID: "attempt"}
	ready := make(chan struct{})
	close(ready)
	p := &recordingProcess{terminated: make(chan struct{}, 4)}
	job := seam.JobRecord{JobTarget: target}
	job.Producer = seam.JobProducer{PrincipalID: "p", HostID: "h"}
	e := &execution{job: job, process: p, ready: ready, done: make(chan struct{}), launchCancel: func() {}}
	a := &Authority{Options: Options{Store: store, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))}, live: map[seam.JobTarget]*execution{target: e}}
	return a, p, target
}

func stopper(target seam.JobTarget, id string) seam.JobCancelCommand {
	return seam.JobCancelCommand{JobTarget: seam.JobTarget{JobID: target.JobID}, CommandID: seam.OpaqueID(id),
		Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "p", HostID: "h"}}}
}

// The stop ends the process group before the record is written, needs no attempt id, and a
// repeat is a success that says so.
func TestCancelKillsBeforeRecordAndRepeatSucceeds(t *testing.T) {
	store := &gatedStore{entered: make(chan struct{}, 4), release: make(chan struct{})}
	a, p, target := cancelRig(store)
	type result struct {
		admission seam.JobCancelAdmission
		err       error
	}
	first := make(chan result, 1)
	go func() {
		admission, err := a.Cancel(context.Background(), stopper(target, "one"))
		first <- result{admission, err}
	}()
	select {
	case <-p.terminated:
	case <-time.After(5 * time.Second):
		t.Fatal("process was not ended")
	}
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		t.Fatal("record was not attempted")
	}
	select {
	case r := <-first:
		t.Fatalf("Cancel returned before its record was written: %+v", r)
	default:
	}
	close(store.release) // the record may now be written
	r := <-first
	if r.err != nil || r.admission.Disposition != seam.JobCancelStopping || r.admission.Job.JobAttemptID != "attempt" {
		t.Fatalf("first stop %+v: %v", r.admission, r.err)
	}
	again, err := a.Cancel(context.Background(), stopper(target, "two"))
	if err != nil || again.Disposition != seam.JobCancelAlreadyStopping {
		t.Fatalf("repeat stop %+v: %v", again, err)
	}
	a.controls.Wait()
	if p.calls.Load() != 2 {
		t.Fatalf("terminate requests = %d; each stop sends one (a repeat is harmless), and the worker after the record sends none", p.calls.Load())
	}
}

// A pending record can only hold up its own replay. A distinct command
// reaches the process immediately, even while the first writer is blocked.
func TestCancelConcurrentReplayAndFreshStop(t *testing.T) {
	store := &gatedStore{entered: make(chan struct{}, 4), release: make(chan struct{})}
	a, p, target := cancelRig(store)
	done := make(chan error, 3)
	stop := func(id string) {
		_, err := a.Cancel(context.Background(), stopper(target, id))
		done <- err
	}
	go stop("one")
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		close(store.release)
		t.Fatal("first request never reached the store")
	}
	go stop("one")
	go stop("two")
	select {
	case <-store.entered:
	case <-time.After(5 * time.Second):
		close(store.release)
		t.Fatal("fresh stop blocked on another command")
	}
	close(store.release)
	for range 3 {
		if err := <-done; err != nil {
			t.Fatal(err)
		}
	}
	a.controls.Wait()
	if got := p.calls.Load(); got != 2 {
		t.Fatalf("two commands and a replay issued %d requests", got)
	}
}

// A record that cannot be written does not turn an effective stop into an error.
func TestCancelRecordFailureAfterKillStillSucceeds(t *testing.T) {
	store := &gatedStore{entered: make(chan struct{}, 4), release: make(chan struct{}), err: errors.New("disk busy")}
	close(store.release)
	a, p, target := cancelRig(store)
	admission, err := a.Cancel(context.Background(), stopper(target, "one"))
	if err != nil || !admission.Job.CancelRequested || p.calls.Load() != 1 {
		t.Fatalf("stop %+v: %v (terminate calls %d)", admission, err, p.calls.Load())
	}
	a.controls.Wait()
}

// The one authority check kept: only the job's own principal may stop it, and
// a refused actor ends nothing.
func TestCancelWrongActorEndsNothing(t *testing.T) {
	store := &gatedStore{entered: make(chan struct{}, 4), release: make(chan struct{})}
	close(store.release)
	a, p, target := cancelRig(store)
	command := stopper(target, "one")
	command.Actor.Endpoint.PrincipalID = "someone-else"
	if _, err := a.Cancel(context.Background(), command); err == nil {
		t.Fatal("a different principal stopped the job")
	}
	if p.calls.Load() != 0 {
		t.Fatalf("terminate requests = %d for a refused actor", p.calls.Load())
	}
}

// Any endpoint of the job's own principal may stop it: the phone stopping a
// command a goal turn started (its producer is the Gormlin host) is the same
// operator (gormlin_bugs:256, ruling gormlin:185).
func TestCancelFromAnotherEndpointOfTheSamePrincipal(t *testing.T) {
	store := &gatedStore{entered: make(chan struct{}, 4), release: make(chan struct{})}
	close(store.release)
	a, p, target := cancelRig(store)
	command := stopper(target, "phone")
	command.Actor.Endpoint.HostID = "phone-endpoint"
	if _, err := a.Cancel(context.Background(), command); err != nil {
		t.Fatalf("the same principal on another endpoint was refused: %v", err)
	}
	if p.calls.Load() == 0 {
		t.Fatal("the job was not stopped")
	}
}
