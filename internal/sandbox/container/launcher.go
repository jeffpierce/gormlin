package container

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Launcher decorates the command-job launcher so a container started by Wrap
// is force-stopped when its job is terminated or closed. Killing only the
// `<runtime> run` CLI (taskkill /F on Windows) would leave the container
// running. Specs that Wrap did not produce pass through unchanged.
type Launcher struct {
	Inner   seam.JobProcessLauncher
	Manager *Manager
}

var _ seam.JobProcessLauncher = (*Launcher)(nil)

func (l *Launcher) Start(ctx context.Context, spec seam.JobProcessSpec, sink seam.JobOutputSink) (seam.JobProcess, error) {
	kill, ok := l.Manager.claim(spec)
	process, err := l.Inner.Start(ctx, spec, sink)
	if !ok || process == nil {
		return process, err
	}
	uncertain := err != nil
	if uncertain {
		err = errors.Join(err, seam.ErrJobProcessExternalOutcomeUnknown)
	}
	return &containerProcess{JobProcess: process, kill: kill, log: l.Manager, launchUncertain: uncertain}, err
}

type containerProcess struct {
	seam.JobProcess
	kill             func(context.Context) error
	log              *Manager
	exited           atomic.Bool
	stopMu           sync.Mutex
	stopErr          error
	stopAccepted     bool
	launchUncertain  bool
	cleanupUncertain atomic.Bool
}

func (p *containerProcess) Terminate(ctx context.Context) error {
	if !p.exited.Load() {
		p.cleanupUncertain.Store(true)
	}
	return errors.Join(p.stop(ctx, "terminate"), p.JobProcess.Terminate(ctx))
}

func (p *containerProcess) Wait(ctx context.Context) (seam.JobProcessExit, error) {
	exit, err := p.JobProcess.Wait(ctx)
	// Output-drain errors do not erase a naturally observed root/group exit.
	// A prior forced cleanup still retains its independent uncertainty.
	if exit.RootExited && exit.GroupEmpty {
		p.exited.Store(true)
	}
	if p.launchUncertain {
		err = errors.Join(err, seam.ErrJobProcessExternalOutcomeUnknown)
	}
	return exit, err
}

func (p *containerProcess) Close() error {
	if !p.exited.Load() {
		p.cleanupUncertain.Store(true)
	}
	p.stopMu.Lock()
	needsStop := !p.exited.Load() || p.stopErr != nil
	p.stopMu.Unlock()
	var err error
	if needsStop {
		err = p.stop(context.Background(), "close")
	}
	nativeErr := p.JobProcess.Close()
	if p.launchUncertain || p.cleanupUncertain.Load() {
		// A remote create request may outlive its CLI. Neither a dead CLI nor
		// an earlier kill/not-found response establishes that request's outcome.
		err = errors.Join(err, seam.ErrJobProcessExternalOutcomeUnknown)
	}
	return errors.Join(err, nativeErr)
}

func (p *containerProcess) ObserveCleanup(ctx context.Context) (seam.JobProcessExit, error) {
	exit, err := seam.ObserveJobCleanup(ctx, p.JobProcess)
	p.stopMu.Lock()
	defer p.stopMu.Unlock()
	if p.launchUncertain || p.cleanupUncertain.Load() {
		err = errors.Join(err, seam.ErrJobProcessExternalOutcomeUnknown)
	}
	return exit, errors.Join(err, p.stopErr)
}

func (p *containerProcess) stop(ctx context.Context, why string) error {
	p.stopMu.Lock()
	defer p.stopMu.Unlock()
	if p.stopAccepted {
		return nil
	}
	p.stopErr = p.kill(ctx)
	if p.stopErr == nil {
		p.stopAccepted = true
	}
	if p.stopErr != nil {
		p.log.log.WarnContext(ctx, "sandbox.container.kill failed", "module", "sandbox.container",
			"reason", why, "cause", p.stopErr.Error(), "effect", "container may keep running; owner retained")
	}
	return p.stopErr
}

// claim returns the kill function registered for a spec Wrap produced.
func (m *Manager) claim(spec seam.JobProcessSpec) (func(context.Context) error, bool) {
	for i, arg := range spec.Args {
		if arg == "--name" && i+1 < len(spec.Args) {
			if kill, ok := m.pending.LoadAndDelete(spec.Args[i+1]); ok {
				return kill.(func(context.Context) error), true
			}
			return nil, false
		}
	}
	return nil, false
}
