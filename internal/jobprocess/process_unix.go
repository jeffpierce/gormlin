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
	mu          sync.Mutex
	root        *os.Process
	id          seam.HostProcessIdentity
	pipes       *processPipes
	log         *slog.Logger
	done        chan struct{}
	force       chan struct{}
	readersDone chan struct{}
	pipeDone    chan pipeResult
	result      seam.JobProcessExit
	resultErr   error
	cleanup     func()
	closeOnce   sync.Once
	closeErr    error
	closed      bool
}

func newUnixProcess(root *os.Process, id seam.HostProcessIdentity, pipes *processPipes, sink seam.JobOutputSink, log *slog.Logger, cleanup func()) *unixProcess {
	p := &unixProcess{root: root, id: id, pipes: pipes, log: log, cleanup: cleanup,
		done: make(chan struct{}), force: make(chan struct{}), readersDone: make(chan struct{}), pipeDone: make(chan pipeResult, 2)}
	var readers sync.WaitGroup
	readers.Add(2)
	go func() { defer readers.Done(); readPipe(pipes.out, seam.JobStdout, sink, p.pipeDone) }()
	go func() { defer readers.Done(); readPipe(pipes.stderr, seam.JobStderr, sink, p.pipeDone) }()
	go func() { readers.Wait(); close(p.readersDone) }()
	go p.observe()
	return p
}

func (p *unixProcess) Identity() seam.HostProcessIdentity { return p.id }

func (p *unixProcess) Terminate(ctx context.Context) error {
	if ctx != nil && ctx.Err() != nil {
		return failure("terminate_before_request", ctx.Err())
	}
	select {
	case <-p.done:
		if p.result.GroupEmpty {
			return nil
		}
	default:
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return failure("terminate_closed", errors.New("owned process is closed"))
	}
	if p.root == nil || p.id.PID == 0 {
		return failure("terminate_process_unavailable", errors.New("owned process identity is unavailable"))
	}
	if err := procgroup.Kill(int(p.id.PID)); err != nil {
		wrapped := failure("terminate_request", err)
		p.log.Error("job group termination rejected", append([]any{"module", "jobs", "pid", p.id.PID, "pgid", p.id.PID}, errorFields(wrapped)...)...)
		return wrapped
	}
	p.log.Info("job group termination requested", "module", "jobs", "pid", p.id.PID, "pgid", p.id.PID,
		"creation_token", p.id.CreationToken, "terminal_observed", false)
	return nil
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
		<-p.readersDone
		p.mu.Lock()
		p.closed = true
		p.mu.Unlock()
		p.log.Info("job owned resources closed", "module", "jobs", "pid", p.id.PID,
			"root_exited", p.result.RootExited, "group_empty", p.result.GroupEmpty)
	})
	return p.closeErr
}

var _ seam.JobProcess = (*unixProcess)(nil)
