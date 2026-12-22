//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

type process struct {
	mu                  sync.Mutex // Serializes only short native handle calls and final closure.
	job, root           windows.Handle
	thread              windows.Handle
	assigned            bool
	closeMu             sync.Mutex
	closeRequestStarted bool
	closeRequestErr     error
	terminateAttempted  bool // Protected by mu; includes direct Terminate calls.
	terminateKnown      bool
	terminateErr        error
	forceOnce           sync.Once
	cleanup             seam.JobProcessExit
	id                  seam.HostProcessIdentity
	pipes               *processPipes
	log                 *slog.Logger
	done, force         chan struct{}
	readersDone         chan struct{}
	pipeDone            chan pipeResult
	result              seam.JobProcessExit
	resultErr           error
	escapedCancelBound  bool                         // published by done; owned members ended and output callbacks joined
	rootExit            atomic.Pointer[rootExitFact] // set once when the observer first sees the root exit
	seq                 uint64                       // creation order among live jobs; 0 when unregistered
	escapes             *escapeTracker               // descendants that left the job (escape_windows.go)
	starts              *startWatch                  // Project commands only; nil otherwise
}

func newProcess(job, root, thread windows.Handle, assigned bool, id seam.HostProcessIdentity, pipes *processPipes, sink seam.JobOutputSink, log *slog.Logger, starts *startWatch) *process {
	p := &process{job: job, root: root, thread: thread, assigned: assigned, id: id, pipes: pipes, log: log,
		done: make(chan struct{}), force: make(chan struct{}), readersDone: make(chan struct{}), pipeDone: make(chan pipeResult, 2),
		escapes: newEscapeTracker(id.PID), starts: starts}
	registerJob(p)
	var readers sync.WaitGroup
	readers.Add(2)
	go func() {
		defer readers.Done()
		readPipe(pipes.out, func() error { return pipes.readers.close(0, pipes.out) }, seam.JobStdout, sink, p.pipeDone)
	}()
	go func() {
		defer readers.Done()
		readPipe(pipes.stderr, func() error { return pipes.readers.close(1, pipes.stderr) }, seam.JobStderr, sink, p.pipeDone)
	}()
	go func() { readers.Wait(); close(p.readersDone) }()
	go p.observe()
	return p
}

func (p *process) Identity() seam.HostProcessIdentity { return p.id }

func (p *process) Terminate(ctx context.Context) error {
	err, notice := p.terminateRequest(ctx)
	if notice != nil {
		notice()
	}
	return err
}

func (p *process) terminateRequest(ctx context.Context) (error, func()) {
	if err := ctx.Err(); err != nil {
		return failure("terminate_before_request", err), nil
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return failure("terminate_before_request", err), nil
	}
	if p.job == 0 {
		return failure("terminate_closed", errors.New("owned job handle is closed")), nil
	}
	if p.terminateAttempted {
		return p.terminateErr, nil
	}
	p.terminateAttempted, p.terminateKnown = true, false
	p.terminateErr = failure("terminate_unconfirmed", seam.ErrJobProcessTerminateUnconfirmed)
	var err error
	var spared func()
	// Escapees first, then the job's own group, then escapees started meanwhile.
	escaped := p.terminateWithEscapes(func() {
		if p.assigned {
			err, spared = p.terminateGroupLocked()
		} else {
			err = windows.TerminateJobObject(p.job, 1)
		}
	})
	if !p.assigned && p.root != 0 {
		err = errors.Join(err, windows.TerminateProcess(p.root, 1))
	}
	if err != nil {
		wrapped := failure("terminate_request", err)
		// Only a returned refusal permits another request. Success and
		// an uncertain outcome remain latched.
		p.terminateAttempted = false
		p.terminateErr, p.terminateKnown = wrapped, true
		return wrapped, func() {
			if spared != nil {
				spared()
			}
			escaped()
			p.log.Error("job group termination rejected", append([]any{"module", "jobs", "pid", p.id.PID}, errorFields(wrapped)...)...)
		}
	}
	p.terminateErr, p.terminateKnown = nil, true
	return nil, func() {
		if spared != nil {
			spared()
		}
		escaped()
		p.log.Info("job group termination requested", "module", "jobs", "pid", p.id.PID,
			"creation_token", p.id.CreationToken, "terminal_observed", false)
	}
}

func (p *process) Wait(ctx context.Context) (seam.JobProcessExit, error) {
	// A group-observation error leaves lifetime untouched. Before finalizing an
	// output capture in that case, the owner must record cleanup intent and Close.
	select {
	case <-p.done:
		return p.final()
	default:
	}
	select {
	case <-p.done:
		return p.final()
	case <-ctx.Done():
		select {
		case <-p.done:
			return p.final()
		default:
		}
		p.log.Debug("job observation wait ended", "module", "jobs", "pid", p.id.PID, "process_lifetime_changed", false)
		return seam.JobProcessExit{}, ctx.Err()
	}
}

func (p *process) final() (seam.JobProcessExit, error) {
	// done establishes publication. Return an independent pointer to immutable facts.
	result := p.result
	if result.RootExitCode != nil {
		value := *result.RootExitCode
		result.RootExitCode = &value
	}
	return result, p.resultErr
}

func closeNative(stage string, handle windows.Handle) error {
	if err := windows.CloseHandle(handle); err != nil {
		return failure(stage, err)
	}
	return nil
}

var _ seam.JobProcess = (*process)(nil)
