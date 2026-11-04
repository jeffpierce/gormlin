//go:build darwin || linux

package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Shell owns no AppKit window. Its top-level window, shell BrowserView, and
// Browser-tab BrowserView are all owned by one CEF Host on the process main
// thread. StartCEFWindow prepares the shell; AttachCEFShell creates the window
// after the caller has entered cef.RunMainThread.
type Shell struct {
	opts Options
	log  *slog.Logger

	mu                 sync.RWMutex
	shutdownMu         sync.Mutex
	host               *cef.Host
	shellHandle        cef.Handle
	contentHandle      cef.Handle
	shellURL           string
	nativeHandle       uintptr
	pageHandler        func(string, json.RawMessage)
	navHandler         func(string)
	pageState          cefPageState
	pageChannelRetired atomic.Bool
	terminalErr        error
	done               chan struct{}
	doneOnce           sync.Once
	layoutDone         <-chan struct{}
}

var _ seam.PageChannel = (*Shell)(nil)

func StartCEFWindow(ctx context.Context, opts Options) (*Shell, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if opts.BrowserCachePath == "" || opts.BrowserLogPath == "" {
		return nil, fmt.Errorf("shell: CEF cache and log paths must both be set")
	}
	return &Shell{opts: opts, log: slog.Default(), done: make(chan struct{})}, nil
}

func Start(ctx context.Context, opts Options) (*Shell, error) { return StartCEFWindow(ctx, opts) }

func (s *Shell) AttachCEFShell(ctx context.Context, log *slog.Logger, shellURL string) (*cef.Host, cef.Handle, error) {
	if s == nil {
		return nil, 0, fmt.Errorf("shell: CEF shell is not started")
	}
	s.mu.RLock()
	attached := s.host != nil
	s.mu.RUnlock()
	if attached {
		return nil, 0, fmt.Errorf("shell: CEF host is already attached")
	}
	if log == nil {
		log = slog.Default()
	}
	if err := os.MkdirAll(s.opts.BrowserCachePath, 0o700); err != nil {
		return nil, 0, fmt.Errorf("shell: create CEF cache: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(s.opts.BrowserLogPath), 0o755); err != nil {
		return nil, 0, fmt.Errorf("shell: create CEF log directory: %w", err)
	}
	if err := cef.ConfigureShellResources(s.opts.ArtifactsHost, s.opts.ArtifactsFolder, s.opts.ObjectsFolder); err != nil {
		return nil, 0, fmt.Errorf("shell: configure CEF preview resources: %w", err)
	}
	host, err := cef.Start(ctx, cef.Options{
		Title: s.opts.Title, CachePath: s.opts.BrowserCachePath, LogPath: s.opts.BrowserLogPath, Log: log,
	})
	if err != nil {
		return nil, 0, fmt.Errorf("shell: CEF host start: %w", err)
	}
	cleanup := func(cause error) (*cef.Host, cef.Handle, error) {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if shutdownErr := host.Shutdown(shutdownCtx); shutdownErr != nil {
			cause = errors.Join(cause, fmt.Errorf("shell: clean up failed CEF attachment: %w", shutdownErr))
		}
		return nil, 0, cause
	}
	bounds := s.opts.bounds()
	layout, restored, layoutErr := restoreWindowLayout(s.opts.WindowStatePath, bounds)
	if layoutErr != nil {
		log.Warn("shell window layout restore unavailable", "effect", "default_window_size_used", "module", "shell", "cause", layoutErr)
	}
	if restored {
		bounds = Bounds{X: layout.X, Y: layout.Y, Width: layout.Width, Height: layout.Height}
	}
	shellHandle, err := host.CreateShellWindow("about:blank", cef.Rect{X: bounds.X, Y: bounds.Y, W: bounds.Width, H: bounds.Height})
	if err != nil {
		return cleanup(fmt.Errorf("shell: create CEF Views window: %w", err))
	}
	contentHandle, err := host.CreateBrowser("about:blank", cef.Rect{W: 1, H: 1})
	if err != nil {
		return cleanup(fmt.Errorf("shell: create Browser View: %w", err))
	}
	if err := host.Show(contentHandle, false); err != nil {
		return cleanup(fmt.Errorf("shell: hide Browser View: %w", err))
	}
	nativeHandle, err := host.NativeWindowHandle()
	if err != nil || nativeHandle == 0 {
		return cleanup(fmt.Errorf("shell: CEF native window handle unavailable: %w", err))
	}
	layoutWriter := newWindowLayoutWriter(s.opts.WindowStatePath, layout)
	layoutDone := observeWindowLayout(host, layoutWriter, log)
	if restored && layout.Maximized {
		if err := host.WindowAction("maximize"); err != nil {
			log.Warn("shell window maximize restore failed", "effect", "window_not_maximized", "module", "shell", "cause", err)
		} else if err := layoutWriter.observe(cef.WindowBounds{Maximized: true}); err != nil {
			log.Warn("shell window maximize state save failed", "effect", "maximize_state_not_remembered", "module", "shell", "cause", err)
		}
	}
	s.mu.Lock()
	s.host, s.shellHandle, s.contentHandle, s.layoutDone = host, shellHandle, contentHandle, layoutDone
	s.shellURL, s.nativeHandle, s.log = shellURL, nativeHandle, log
	s.mu.Unlock()
	s.logReceipt("shell.cef.attached", "window_owner", "cef_views", "shell_handle", shellHandle,
		"content_handle", contentHandle, "native_window", fmt.Sprintf("0x%x", nativeHandle),
		"pending_shell_url", RedactNavigationURL(shellURL))
	go s.watchCEFWindow(host)
	if err := s.startTray(); err != nil {
		log.Warn("shell menu-bar item unavailable", "effect", "no_menu_bar_item", "module", "shell", "cause", err)
	}
	return host, shellHandle, nil
}

func (s *Shell) logReceipt(message string, args ...any) {
	s.mu.RLock()
	log := s.log
	s.mu.RUnlock()
	if log == nil {
		log = slog.Default()
	}
	log.Info(message, append([]any{seam.LogKeyModule, string(seam.ModuleShell), "receipt", true}, args...)...)
}

func (s *Shell) HWND() uintptr {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.nativeHandle
}

func (s *Shell) CEFShellHandle() (cef.Handle, bool) {
	if s == nil {
		return 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.shellHandle, s.host != nil && s.shellHandle != 0
}

func (s *Shell) BrowserChild() (*cef.Host, cef.Handle, bool) {
	if s == nil {
		return nil, 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.host, s.contentHandle, s.host != nil && s.contentHandle != 0
}

func (s *Shell) SetBrowserBounds(r cef.Rect, visible bool) error {
	host, handle, ok := s.BrowserChild()
	if !ok {
		return fmt.Errorf("shell: Browser View unavailable for bounds")
	}
	if err := host.SetBounds(handle, r); err != nil {
		return fmt.Errorf("shell: Browser View bounds: %w", err)
	}
	if err := host.Show(handle, visible); err != nil {
		return fmt.Errorf("shell: Browser View visibility: %w", err)
	}
	s.logReceipt("shell.cef.bounds", "handle", handle, "x", r.X, "y", r.Y,
		"w", r.W, "h", r.H, "visible", visible)
	return nil
}
