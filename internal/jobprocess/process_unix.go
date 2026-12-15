//go:build unix

package jobprocess

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/procgroup"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type unixProcess struct {
	mu                 sync.Mutex
	root               *os.Process
	id                 seam.HostProcessIdentity
	pipes              *processPipes
	log                *slog.Logger
	done               chan struct{}
	force              chan struct{}
	readersDone        chan struct{}
	pipeDone           chan pipeResult
	result             seam.JobProcessExit
	resultErr          error
	cleanup            func()
	closeOnce          sync.Once
	closeErr           error
	closed             bool
	terminateAttempted bool
	terminateErr       error
}

func newUnixProcess(root *os.Process, id seam.HostProcessIdentity, pipes *processPipes, sink seam.JobOutputSink, log *slog.Logger, cleanup func()) *unixProcess {
	p := &unixProcess{root: root, id: id, pipes: pipes, log: log, cleanup: cleanup,
		done: make(chan struct{}), force: make(chan struct{}), readersDone: make(chan struct{}), pipeDone: make(chan pipeResult, 2)}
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

func (p *unixProcess) Identity() seam.HostProcessIdentity { return p.id }

func (p *unixProcess) Terminate(ctx context.Context) error {
	err, notice := p.terminateRequest(ctx)
	if notice != nil {
		notice()
	}
	return err
}

// terminateRequest records the native outcome before returning a diagnostic.
// Callers that own a broader cleanup lock emit that diagnostic after release.
func (p *unixProcess) terminateRequest(ctx context.Context) (error, func()) {
	if ctx != nil && ctx.Err() != nil {
		return failure("terminate_before_request", ctx.Err()), nil
	}
	select {
	case <-p.done:
		if p.result.GroupEmpty {
			return nil, nil
		}
	default:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return failure("terminate_closed", errors.New("owned process is closed")), nil
	}
	if p.root == nil || p.id.PID == 0 {
		return failure("terminate_process_unavailable", errors.New("owned process identity is unavailable")), nil
	}
	if p.terminateAttempted {
		return p.terminateErr, nil
	}
	// The request is owned before the system call. A panic must not cause a
	// later caller to issue the same uncertain signal again.
	p.terminateAttempted = true
	p.terminateErr = failure("terminate_unconfirmed", seam.ErrJobProcessTerminateUnconfirmed)
	if err := procgroup.Kill(int(p.id.PID)); err != nil {
		wrapped := failure("terminate_request", err)
		// A returned refusal permits another request against this group.
		p.terminateAttempted = false
		p.terminateErr = wrapped
		return wrapped, func() {
			p.log.Error("job group termination rejected", append([]any{"module", "jobs", "pid", p.id.PID, "pgid", p.id.PID}, errorFields(wrapped)...)...)
		}
	}
	p.terminateErr = nil
	return nil, func() {
		p.log.Info("job group termination requested", "module", "jobs", "pid", p.id.PID, "pgid", p.id.PID,
			"creation_token", p.id.CreationToken, "terminal_observed", false)
	}
}

func (p *unixProcess) Wait(ctx context.Context) (seam.JobProcessExit, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	select {
	case <-p.done:
		return p.final()
	default:
	}
	select {
	case <-p.done:
		return p.final()
	case <-ctx.Done():
		return seam.JobProcessExit{}, ctx.Err()
	}
}

func (p *unixProcess) final() (seam.JobProcessExit, error) {
	result := p.result
	if result.RootExitCode != nil {
		code := *result.RootExitCode
		result.RootExitCode = &code
	}
	return result, p.resultErr
}

func (p *unixProcess) Close() error {
	var notices []func()
	p.closeOnce.Do(func() {
		// Once treats a panic as completion. Publish uncertainty first so a
		// subsequent Close cannot report success or repeat a signal blindly.
		p.closeErr = failure("close_unconfirmed", errors.New("owned resource close did not complete"))
		notices = append(notices, func() {
			p.log.Info("job owned resources closing", "module", "jobs", "pid", p.id.PID, "live_close_kills_group", true)
		})
		var closeErr error
		var notice func()
		select {
		case <-p.done:
			if !p.result.GroupEmpty {
				closeErr, notice = p.terminateRequest(context.Background())
			}
		default:
			closeErr, notice = p.terminateRequest(context.Background())
		}
		if notice != nil {
			notices = append(notices, notice)
		}
		timer := time.NewTimer(seam.JobPipeDrainTimeout + time.Second)
		select {
		case <-p.done:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		case <-timer.C:
			close(p.force)
			readerErr := p.pipes.closeReaders()
			closeErr = errors.Join(closeErr, readerErr)
			if readerErr != nil {
				p.closeErr = errors.Join(closeErr, failure("cleanup_unresolved", errors.New("reader close failed; callbacks and group end remain unconfirmed")))
				return
			}
			<-p.done
		}
		readerErr := p.pipes.closeReaders()
		closeErr = errors.Join(closeErr, readerErr)
		if readerErr != nil {
			p.closeErr = errors.Join(closeErr, failure("cleanup_unresolved", errors.New("reader close failed; callbacks remain unconfirmed")))
			return
		}
		<-p.readersDone
		if !p.result.RootExited || !p.result.GroupEmpty {
			closeErr = errors.Join(closeErr, failure("cleanup_unresolved", errors.New("owned root/group end remains unconfirmed")))
		}
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		p.closeErr = closeErr
		notices = append(notices, func() {
			p.log.Info("job owned resources closed", "module", "jobs", "pid", p.id.PID,
				"root_exited", p.result.RootExited, "group_empty", p.result.GroupEmpty)
		})
	})
	flushCloseNotices(notices)
	return p.closeErr
}

var _ seam.JobProcess = (*unixProcess)(nil)

// NativeProcessGroupRecoveryIdentity permits the existing qualified Unix
// recovery path, not unqualified numeric-PID signaling by generic decorators.
func (p *unixProcess) NativeProcessGroupRecoveryIdentity() seam.HostProcessIdentity { return p.id }
