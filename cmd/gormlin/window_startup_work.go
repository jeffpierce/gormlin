package main

import (
	"context"
	"errors"
)

func (w *windowStartup) beginStartupWork(parent context.Context) (context.Context, func(), error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closing {
		return nil, nil, errors.New("window startup paused for close")
	}
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	w.closeWork.startupCancel = cancel
	w.closeWork.startupDone = done
	return ctx, func() {
		cancel()
		w.mu.Lock()
		if w.closeWork.startupDone == done {
			w.closeWork.startupCancel = nil
			w.closeWork.startupDone = nil
		}
		close(done)
		w.mu.Unlock()
	}, nil
}
func (w *windowStartup) cancelStartupWork(ctx context.Context) error {
	w.mu.RLock()
	cancel, done := w.closeWork.startupCancel, w.closeWork.startupDone
	w.mu.RUnlock()
	if cancel != nil {
		cancel()
	}
	if done == nil {
		return nil
	}
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
