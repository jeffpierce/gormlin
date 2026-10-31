//go:build windows

package shell

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync/atomic"

	"golang.org/x/sys/windows"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Shell describes the CEF-owned top-level window and its two BrowserViews.
// Native handles are readback identities; CEF owns their creation and pump.
type Shell struct {
	opts               Options
	hwnd               windows.HWND
	cefChildHWND       atomic.Uintptr
	done               chan struct{}
	layoutDone         <-chan struct{}
	terminalErr        error // published before done closes
	pageHandler        atomic.Pointer[func(kind string, raw json.RawMessage)]
	navHandler         atomic.Pointer[func(url string)]
	pageChannelRetired atomic.Bool
	tray               *tray
}

var _ seam.PageChannel = (*Shell)(nil)

func Start(ctx context.Context, opts Options) (*Shell, error) {
	return StartCEFWindow(ctx, opts)
}

func (s *Shell) logReceipt(message string, args ...any) {
	fields := make([]any, 0, len(args)+4)
	fields = append(fields, seam.LogKeyModule, string(seam.ModuleShell), "receipt", true)
	fields = append(fields, args...)
	slog.Info(message, fields...)
}

func (s *Shell) OnNavigationCompleted(handler func(string)) {
	if handler == nil {
		s.navHandler.Store(nil)
		return
	}
	s.navHandler.Store(&handler)
}
