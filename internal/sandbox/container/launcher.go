package container

import (
	"context"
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
	return &containerProcess{JobProcess: process, kill: kill, log: l.Manager}, err
}

type containerProcess struct {
	seam.JobProcess
	kill   func(context.Context) error
	log    *Manager
	exited atomic.Bool
}

func (p *containerProcess) Terminate(ctx context.Context) error {
	p.stop(ctx, "terminate")
	return p.JobProcess.Terminate(ctx)
}

func (p *containerProcess) Wait(ctx context.Context) (seam.JobProcessExit, error) {
	exit, err := p.JobProcess.Wait(ctx)
	if exit.RootExited {
		p.exited.Store(true)
	}
	return exit, err
}

func (p *containerProcess) Close() error {
	if !p.exited.Load() {
		p.stop(context.Background(), "close")
	}
	return p.JobProcess.Close()
}

func (p *containerProcess) stop(ctx context.Context, why string) {
	if err := p.kill(ctx); err != nil {
		p.log.log.WarnContext(ctx, "sandbox.container.kill failed", "module", "sandbox.container",
			"reason", why, "cause", err.Error(), "effect", "container may keep running")
	}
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
