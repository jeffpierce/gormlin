//go:build darwin || linux

package shell

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Shell) AttachCEFPageChannel() error {
	host, handle, ok := s.cefShell()
	if !ok {
		return fmt.Errorf("shell: CEF PageChannel requires an attached shell browser")
	}
	if err := host.BindShellChannel(handle, s.deliverPageMessage); err != nil {
		return fmt.Errorf("shell: bind CEF PageChannel: %w", err)
	}
	s.logReceipt("shell.cef.page_channel.bound", "handle", handle)
	return nil
}

func (s *Shell) cefShell() (*cef.Host, cef.Handle, bool) {
	if s == nil {
		return nil, 0, false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.host, s.shellHandle, s.host != nil && s.shellHandle != 0
}

func (s *Shell) PostToPage(module seam.ModuleName, kind string, payload any) error {
	return s.PostToPageContext(context.Background(), module, kind, payload)
}

// PostToPageContext is PostToPage for a caller that says whether it posts the
// message again if it fails (seam.ContextPageChannel).
func (s *Shell) PostToPageContext(ctx context.Context, module seam.ModuleName, kind string, payload any) error {
	message, err := marshalPageEnvelope(kind, payload)
	if err != nil {
		return err
	}
	host, handle, ok := s.cefShell()
	if !ok {
		if s != nil && s.pageChannelRetired.Load() {
			return cefPageChannelClosedError(kind)
		}
		return fmt.Errorf("shell: CEF PageChannel unavailable for %q", kind)
	}
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError(kind)
	}
	return s.pageState.post(ctx, module, host, handle, kind, message, s.logReceipt)
}

// RetireCEFPageChannel fences sends and discards retained state as soon as the
// owning top-level begins closing.
func (s *Shell) RetireCEFPageChannel() {
	if s == nil {
		return
	}
	s.pageChannelRetired.Store(true)
	s.pageState.retire()
}

// BeginCEFPageActivation marks the renderer inactive for a new document; pending
// latest-state snapshots are kept and replayed once it activates.
func (s *Shell) BeginCEFPageActivation() {
	if s != nil && !s.pageChannelRetired.Load() {
		s.pageState.beginActivation()
	}
}

func (s *Shell) FlushCEFPageState() error {
	host, handle, ok := s.cefShell()
	if !ok {
		if s != nil && s.pageChannelRetired.Load() {
			return cefPageChannelClosedError("state replay")
		}
		return fmt.Errorf("shell: CEF PageChannel unavailable for state replay")
	}
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError("state replay")
	}
	return s.pageState.flush(host, handle, s.logReceipt)
}

// FlushCEFPageStateAfterLoad replays held state once the shell's main-frame
// document finished loading (cef_page_state.go flushForLoad). The load number is
// read here, in load-event order; the replay itself runs off the event stream.
func (s *Shell) FlushCEFPageStateAfterLoad() {
	if s == nil || s.pageChannelRetired.Load() {
		return
	}
	host, handle, ok := s.cefShell()
	if !ok {
		return
	}
	load := s.pageState.loadGeneration()
	go func() {
		if err := s.pageState.flushForLoad(load, host, handle, s.logReceipt); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			slog.Error("shell state replay after load failed", "effect", "window_page_may_show_stale_state",
				seam.LogKeyModule, string(seam.ModuleShell), "receipt", true,
				"cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
		}
	}()
}

func (s *Shell) OnPageMessage(handler func(string, json.RawMessage)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.pageHandler = handler
	s.mu.Unlock()
}

func (s *Shell) deliverPageMessage(raw string) {
	envelope, err := parsePageEnvelope(raw)
	if err != nil {
		s.logReceipt("shell.cef.page.invalid_message", "bytes", len(raw))
		return
	}
	s.mu.RLock()
	handler := s.pageHandler
	s.mu.RUnlock()
	if handler != nil {
		handler(envelope.Kind, envelope.Payload)
	}
}

func (s *Shell) OnNavigationCompleted(handler func(string)) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.navHandler = handler
	s.mu.Unlock()
}

func (s *Shell) NavigateCEFShell() error {
	host, handle, ok := s.cefShell()
	if !ok {
		return fmt.Errorf("shell: CEF shell navigation unavailable before attachment")
	}
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError("navigation")
	}
	s.BeginCEFPageActivation()
	s.mu.RLock()
	shellURL := s.shellURL
	s.mu.RUnlock()
	if err := host.Navigate(handle, shellURL); err != nil {
		return fmt.Errorf("shell: CEF shell navigation: %w", err)
	}
	s.logReceipt("shell.cef.navigation.requested", "handle", handle, "url", RedactNavigationURL(shellURL))
	return nil
}

// NavigateCEFShellURL loads another address of the packaged shell document,
// such as the renderer-recovery reload. Only gormlin://shell is accepted.
func (s *Shell) NavigateCEFShellURL(target string) error {
	if !isCEFShellURL(target) {
		return fmt.Errorf("shell: CEF shell navigation refused outside the shell origin")
	}
	host, handle, ok := s.cefShell()
	if !ok {
		return fmt.Errorf("shell: CEF shell navigation unavailable before attachment")
	}
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError("navigation")
	}
	s.BeginCEFPageActivation()
	if err := host.Navigate(handle, target); err != nil {
		return fmt.Errorf("shell: CEF shell navigation: %w", err)
	}
	s.logReceipt("shell.cef.navigation.requested", "handle", handle, "url", RedactNavigationURL(target))
	return nil
}

func (s *Shell) NotifyCEFNavigationCompleted(handle cef.Handle, observedURL string) {
	_, expected, ok := s.cefShell()
	if !ok || expected != handle {
		return
	}
	if !isCEFShellURL(observedURL) {
		return
	}
	s.logReceipt("shell.cef.navigation.completed", "handle", handle,
		"url", RedactNavigationURL(observedURL))
	s.mu.RLock()
	handler := s.navHandler
	s.mu.RUnlock()
	if handler != nil {
		go handler(observedURL)
	}
}
