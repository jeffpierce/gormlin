//go:build windows

package cef

import (
	"context"
	"errors"
	"log/slog"
)

// Start launches the host thread and blocks until it is ready (COM
// initialized, thread ID logged) or setup failed. The returned Host becomes
// the process's activeHost for goCefEvent/goCefSchedulePump dispatch.
func AllocateHost(opts Options) (*Host, error) {
	if err := validateContextOptions(&opts); err != nil {
		return nil, err
	}
	if opts.Log == nil {
		opts.Log = slog.Default()
	}
	h := &Host{
		opts:          opts,
		log:           opts.Log,
		pump:          newPump(opts.Log),
		cmdCh:         make(chan *doRequest, 64),
		browserStopCh: make(chan *doRequest, browserStopQueueCapacity),
		events:        make(chan Event, 256),
		stopCh:        make(chan struct{}),
		doneCh:        make(chan struct{}),
		windowClosing: make(chan struct{}),
		windowClosed:  make(chan struct{}),
		windowBounds:  make(chan WindowBounds, 1),
		taskbarReady:  make(chan struct{}),
		handles:       make(map[Handle]struct{}),
		closeWaiters:  make(map[Handle][]chan struct{}),
		closedAcks:    make(map[Handle]struct{}),
		rendererGone:  make(map[Handle]RenderGoneInfo),
	}

	h.initLifecycle()
	return h, nil
}

func Start(ctx context.Context, opts Options) (*Host, error) {
	h, err := AllocateHost(opts)
	if err != nil {
		return nil, err
	}
	return h, h.Start(ctx)
}

func (h *Host) Start(ctx context.Context) error {
	h.life.startMu.Lock()
	if h.life.started {
		h.life.startMu.Unlock()
		return errors.New("cef: host already started")
	}
	h.life.started = true
	h.life.startMu.Unlock()
	if err := h.claimProcessLifetime(); err != nil {
		h.closeDispatch()
		return err
	}
	ready := make(chan error, 1)
	go h.run(ready)

	select {
	case err := <-ready:
		if err != nil {
			return err
		}
	case <-ctx.Done():
		return ctx.Err()
	}

	setActiveHost(h)
	if err := h.waitRequestContexts(ctx); err != nil {
		return err
	}
	return nil
}
