//go:build windows

package shell

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Done closes after CEF reports destruction of the owning top-level window.
func (s *Shell) Done() <-chan struct{} { return s.done }

func (s *Shell) Err() error {
	select {
	case <-s.done:
		return s.terminalErr
	default:
		return nil
	}
}

func (s *Shell) Stop(ctx context.Context) error {
	select {
	case <-s.done:
		return s.Err()
	default:
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a != nil && a.shell == s {
		if err := a.host.WindowAction("close"); err != nil {
			slog.Warn("shell.cef.views.close_request_failed", "effect", "window_close_not_requested", seam.LogKeyModule,
				string(seam.ModuleShell), "error", err)
		}
	}
	select {
	case <-s.done:
		return s.Err()
	case <-ctx.Done():
		return ctx.Err()
	}
}
