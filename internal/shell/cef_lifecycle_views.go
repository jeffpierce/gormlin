//go:build darwin || linux

package shell

import (
	"context"
	"fmt"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

func (s *Shell) watchCEFWindow(host *cef.Host) {
	<-host.WindowClosed()
	s.RetireCEFPageChannel()
	s.mu.RLock()
	layoutDone := s.layoutDone
	s.mu.RUnlock()
	waitWindowLayoutObserver(layoutDone)
	s.logReceipt("shell.cef.window.closed", "window_owner", "cef_views")
	s.doneOnce.Do(func() { close(s.done) })
}

// Done is the actual CEF WindowDelegate destruction signal. The application
// may now leave its run wait and shut down the shared browser host.
func (s *Shell) Done() <-chan struct{} {
	if s == nil {
		return nil
	}
	return s.done
}

func (s *Shell) Err() error {
	if s == nil {
		return fmt.Errorf("shell: CEF shell is unavailable")
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.terminalErr
}

func (s *Shell) ShutdownCEFChild(ctx context.Context) error {
	if s == nil {
		return nil
	}
	if ctx == nil {
		ctx = context.Background()
	}
	s.RetireCEFPageChannel()
	s.stopTray()
	s.shutdownMu.Lock()
	defer s.shutdownMu.Unlock()
	s.mu.RLock()
	host := s.host
	s.mu.RUnlock()
	if host == nil {
		return nil
	}
	if err := host.Shutdown(ctx); err != nil {
		s.mu.Lock()
		s.terminalErr = err
		s.mu.Unlock()
		return fmt.Errorf("shell: CEF host shutdown: %w", err)
	}
	s.mu.RLock()
	layoutDone := s.layoutDone
	s.mu.RUnlock()
	waitWindowLayoutObserver(layoutDone)
	s.mu.Lock()
	if s.host == host {
		s.host = nil
		s.shellHandle = 0
		s.contentHandle = 0
	}
	s.mu.Unlock()
	s.doneOnce.Do(func() { close(s.done) })
	return nil
}

func (s *Shell) Stop(ctx context.Context) error {
	if err := s.ShutdownCEFChild(ctx); err != nil {
		return err
	}
	if s != nil {
		s.doneOnce.Do(func() { close(s.done) })
	}
	return s.Err()
}
