//go:build windows

package shell

// CEF Views owns the one top-level. Shell keeps its native handle only for
// OS readback and capture; PageChannel authority stays with the shell view.
import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"golang.org/x/sys/windows"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
)

// StartCEFWindow creates the CEF-owned top-level and its shell BrowserView.
// The view starts at about:blank so the caller can bind the channel and assets.
func StartCEFWindow(ctx context.Context, opts Options) (*Shell, error) {
	if opts.BrowserCachePath == "" || opts.BrowserLogPath == "" {
		return nil, fmt.Errorf("shell: CEF cache and log paths must both be set")
	}
	attachMu.Lock()
	busy := attachment != nil
	attachMu.Unlock()
	if busy {
		return nil, fmt.Errorf("shell: CEF host is already attached")
	}
	if err := os.MkdirAll(opts.BrowserCachePath, 0o700); err != nil {
		return nil, fmt.Errorf("shell: create CEF cache: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(opts.BrowserLogPath), 0o755); err != nil {
		return nil, fmt.Errorf("shell: create CEF log directory: %w", err)
	}
	if err := cef.ConfigureShellResources(opts.ArtifactsHost,
		opts.ArtifactsFolder, opts.ObjectsFolder); err != nil {
		return nil, fmt.Errorf("shell: configure CEF preview resources: %w", err)
	}
	host, err := cef.Start(ctx, cef.Options{Title: opts.Title, CachePath: opts.BrowserCachePath,
		LogPath: opts.BrowserLogPath, Log: slog.Default()})
	if err != nil {
		return nil, fmt.Errorf("shell: CEF host start: %w", err)
	}
	cleanup := func(cause error) (*Shell, error) {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return nil, errors.Join(cause, host.Shutdown(shutdownCtx))
	}
	bounds := opts.bounds()
	layout, restored, layoutErr := restoreWindowLayout(opts.WindowStatePath, bounds)
	if layoutErr != nil {
		slog.Warn("shell window layout restore unavailable", "effect", "default_window_size_used", "module", "shell", "cause", layoutErr)
	}
	if restored {
		bounds = Bounds{X: layout.X, Y: layout.Y, Width: layout.Width, Height: layout.Height}
	}
	shellHandle, err := host.CreateShellWindow("about:blank", cef.Rect{X: bounds.X, Y: bounds.Y, W: bounds.Width, H: bounds.Height})
	if err != nil {
		return cleanup(fmt.Errorf("shell: create CEF Views window: %w", err))
	}
	hwnd, err := host.NativeWindowHandle()
	if err != nil || hwnd == 0 {
		return cleanup(fmt.Errorf("shell: CEF Views native handle unavailable: %v", err))
	}
	state, err := host.WindowState()
	if err != nil || !state.Present || !state.Visible || state.Closed {
		return cleanup(fmt.Errorf("shell: CEF Views window not visible: state=%+v error=%v", state, err))
	}
	s := &Shell{opts: opts, done: make(chan struct{}), hwnd: windows.HWND(hwnd)}
	layoutWriter := newWindowLayoutWriter(opts.WindowStatePath, layout)
	s.layoutDone = observeWindowLayout(host, layoutWriter, slog.Default())
	if restored && layout.Maximized {
		if err := host.WindowAction("maximize"); err != nil {
			slog.Warn("shell window maximize restore failed", "effect", "window_not_maximized", "module", "shell", "cause", err)
		} else if err := layoutWriter.observe(cef.WindowBounds{Maximized: true}); err != nil {
			slog.Warn("shell window maximize state save failed", "effect", "maximize_state_not_remembered", "module", "shell", "cause", err)
		}
	}
	a := &cefAttachment{host: host, shell: s, shellHandle: shellHandle}
	attachMu.Lock()
	if attachment != nil {
		attachMu.Unlock()
		return cleanup(fmt.Errorf("shell: CEF host attached during window creation"))
	}
	attachment = a
	attachMu.Unlock()
	s.logReceipt("shell.cef.views.created", "shell_handle", shellHandle,
		"native_window", fmt.Sprintf("0x%X", hwnd), "visible", state.Visible)
	if err := s.startTray(); err != nil {
		slog.Warn("shell tray icon unavailable", "effect", "no_tray_icon", "module", "shell", "cause", err)
	}
	go s.watchCEFWindow(host)
	return s, nil
}

// CEF owns the native message loop. Its WindowDelegate destruction closes
// Shell.Done after operator close or explicit host shutdown.
func (s *Shell) watchCEFWindow(host *cef.Host) {
	<-host.WindowClosed()
	s.stopTray()
	s.RetireCEFPageChannel()
	waitWindowLayoutObserver(s.layoutDone)
	s.logReceipt("shell.cef.views.closed", "source", "cef_window_delegate")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	s.terminalErr = s.ShutdownCEFChild(shutdownCtx)
	cancel()
	close(s.done)
}

// AttachCEFShell adds the separately isolated, initially hidden Browser view.
func (s *Shell) AttachCEFShell(ctx context.Context, log *slog.Logger, shellURL string) (*cef.Host, cef.Handle, error) {
	if s == nil {
		return nil, 0, fmt.Errorf("shell: CEF attachment requires a CEF Views shell")
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	select {
	case <-s.done:
		return nil, 0, fmt.Errorf("shell: CEF window closed before Browser view attachment")
	default:
	}
	attachMu.Lock()
	a := attachment
	if a == nil || a.shell != s || a.shellHandle == 0 || a.handle != 0 {
		attachMu.Unlock()
		return nil, 0, fmt.Errorf("shell: CEF Views shell is unavailable or already attached")
	}
	attachMu.Unlock()
	// BrowserView requires positive bounds even while hidden. StageRect
	// supplies its first operator-visible geometry later.
	contentHandle, err := a.host.CreateBrowser("about:blank", cef.Rect{W: 1, H: 1})
	if err != nil {
		return nil, 0, fmt.Errorf("shell: create Browser content view: %w", err)
	}
	if err := a.host.Show(contentHandle, false); err != nil {
		return nil, 0, fmt.Errorf("shell: hide Browser content view: %w", err)
	}
	childHWND, childErr := a.host.WindowHandle(contentHandle)
	if childErr == nil {
		s.cefChildHWND.Store(childHWND)
	}
	attachMu.Lock()
	if attachment != a {
		attachMu.Unlock()
		return nil, 0, fmt.Errorf("shell: CEF Views window closed during attachment")
	}
	a.handle, a.shellURL = contentHandle, shellURL
	attachMu.Unlock()
	s.logReceipt("shell.cef.views.attached", "shell_handle", a.shellHandle,
		"content_handle", contentHandle, "native_window", fmt.Sprintf("0x%X", uintptr(s.hwnd)),
		"content_hwnd", fmt.Sprintf("0x%X", childHWND), "content_hwnd_error", fmt.Sprint(childErr),
		"pending_shell_url", RedactNavigationURL(shellURL))
	return a.host, a.shellHandle, nil
}

// NavigateCEFShell runs only after the channel and local assets are installed.
func (s *Shell) NavigateCEFShell() error {
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle == 0 || a.shellURL == "" {
		return fmt.Errorf("shell: CEF shell navigation unavailable before attachment")
	}
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError("navigation")
	}
	s.BeginCEFPageActivation()
	if err := a.host.Navigate(a.shellHandle, a.shellURL); err != nil {
		return fmt.Errorf("shell: CEF shell navigation: %w", err)
	}
	s.logReceipt("shell.cef.navigation.requested", "handle", a.shellHandle,
		"url", RedactNavigationURL(a.shellURL))
	return nil
}

// NavigateCEFShellURL loads another address of the packaged shell document,
// such as the renderer-recovery reload. Only gormlin://shell is accepted.
func (s *Shell) NavigateCEFShellURL(target string) error {
	if !isCEFShellURL(target) {
		return fmt.Errorf("shell: CEF shell navigation refused outside the shell origin")
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle == 0 {
		return fmt.Errorf("shell: CEF shell navigation unavailable before attachment")
	}
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError("navigation")
	}
	s.BeginCEFPageActivation()
	if err := a.host.Navigate(a.shellHandle, target); err != nil {
		return fmt.Errorf("shell: CEF shell navigation: %w", err)
	}
	s.logReceipt("shell.cef.navigation.requested", "handle", a.shellHandle,
		"url", RedactNavigationURL(target))
	return nil
}

func (s *Shell) NotifyCEFNavigationCompleted(handle cef.Handle, observedURL string) {
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle != handle {
		return
	}
	if !isCEFShellURL(observedURL) {
		s.logReceipt("shell.cef.navigation.ignored", "handle", handle,
			"url", RedactNavigationURL(observedURL), "reason", "outside_shell_origin")
		return
	}
	s.logReceipt("shell.cef.navigation.completed", "handle", handle,
		"url", RedactNavigationURL(observedURL))
	if h := s.navHandler.Load(); h != nil {
		go (*h)(observedURL)
	}
}
