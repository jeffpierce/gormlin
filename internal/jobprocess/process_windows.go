//go:build windows

package jobprocess

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"golang.org/x/sys/windows"
)

type process struct {
	mu          sync.Mutex // Serializes only short native handle calls and final closure.
	job, root   windows.Handle
	id          seam.HostProcessIdentity
	pipes       *processPipes
	log         *slog.Logger
	done, force chan struct{}
	readersDone chan struct{}
	pipeDone    chan pipeResult
	result      seam.JobProcessExit
	resultErr   error
	closeOnce   sync.Once
	closeErr    error
}

func newProcess(job, root windows.Handle, id seam.HostProcessIdentity, pipes *processPipes, sink seam.JobOutputSink, log *slog.Logger) *process {
	p := &process{job: job, root: root, id: id, pipes: pipes, log: log,
		done: make(chan struct{}), force: make(chan struct{}), readersDone: make(chan struct{}), pipeDone: make(chan pipeResult, 2)}
	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); readPipe(pipes.out, seam.JobStdout, sink, p.pipeDone) }()
	go func() { defer readers.Done(); readPipe(pipes.stderr, seam.JobStderr, sink, p.pipeDone) }()
	go func() { readers.Wait(); close(p.readersDone) }()
	go p.observe()
	return p
}

func (p *process) Identity() seam.HostProcessIdentity { return p.id }

func (p *process) Terminate(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return failure("terminate_before_request", err)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return failure("terminate_before_request", err)
	}
	if p.job == 0 {
		return failure("terminate_closed", errors.New("owned job handle is closed"))
	}
	err := windows.TerminateJobObject(p.job, 1)
	if err != nil {
		wrapped := failure("terminate_request", err)
		p.log.Error("job group termination rejected", append([]any{"module", "jobs", "pid", p.id.PID}, errorFields(wrapped)...)...)
		return wrapped
	}
	p.log.Info("job group termination requested", "module", "jobs", "pid", p.id.PID,
		"creation_token", p.id.CreationToken, "terminal_observed", false)
	return nil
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

func (p *process) Close() error {
	p.closeOnce.Do(func() {
		p.log.Info("job owned resources closing", "module", "jobs", "pid", p.id.PID, "live_close_kills_group", true)
		select {
		case <-p.done:
			if !p.result.GroupEmpty {
				p.closeErr = p.Terminate(context.Background())
			}
		default:
			p.closeErr = p.Terminate(context.Background())
		}
		// Allow the ordinary observer to retain exit/group/drain evidence first.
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
			p.pipes.closeReaders()
			<-p.done
		}
		p.pipes.closeReaders()
		// File.Close unblocks Read, but a callback may still be returning. The
		// port requires prompt callbacks; join them before the caller can Finish.
		<-p.readersDone
		p.mu.Lock()
		if p.root != 0 {
			p.closeErr = errors.Join(p.closeErr, closeNative("root_handle_close", p.root))
			p.root = 0
		}
		if p.job != 0 {
			p.closeErr = errors.Join(p.closeErr, closeNative("job_handle_close", p.job))
			p.job = 0
		}
		p.mu.Unlock()
		fields := []any{"module", "jobs", "pid", p.id.PID, "root_exited", p.result.RootExited, "group_empty", p.result.GroupEmpty}
		if p.closeErr != nil {
			fields = append(fields, errorFields(p.closeErr)...)
		}
		p.log.Info("job owned resources closed", fields...)
	})
	return p.closeErr
}

func closeNative(stage string, handle windows.Handle) error {
	if err := windows.CloseHandle(handle); err != nil {
		return failure(stage, err)
	}
	return nil
}

var _ seam.JobProcess = (*process)(nil)
