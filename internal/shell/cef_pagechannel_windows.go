//go:build windows

package shell

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// AttachCEFPageChannel connects the shell's existing PageChannel contract to
// the exact CEF shell browser before the application document is navigated.
// CEF correlates messages to the selected browser, main frame, and renderer generation.
func (s *Shell) AttachCEFPageChannel() error {
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError("attach")
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle == 0 {
		return fmt.Errorf("shell: CEF PageChannel requires an attached shell browser")
	}
	if err := a.host.BindShellChannel(a.shellHandle, s.deliverPageMessage); err != nil {
		return fmt.Errorf("shell: bind CEF PageChannel: %w", err)
	}
	s.logReceipt("shell.cef.page_channel.bound", "handle", a.shellHandle)
	return nil
}

func (s *Shell) postToCEFPage(ctx context.Context, module seam.ModuleName, kind, message string) error {
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle == 0 {
		if s != nil && s.pageChannelRetired.Load() {
			return cefPageChannelClosedError(kind)
		}
		return fmt.Errorf("shell: CEF PageChannel unavailable for %q", kind)
	}
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError(kind)
	}
	return a.pageState.post(ctx, module, a.host, a.shellHandle, kind, message, s.logReceipt)
}

// RetireCEFPageChannel fences sends and discards retained state as soon as the
// owning top-level accepts close. Attachment teardown remains owned by shutdown.
func (s *Shell) RetireCEFPageChannel() {
	if s == nil {
		return
	}
	s.pageChannelRetired.Store(true)
	attachMu.Lock()
	if a := attachment; a != nil && a.shell == s {
		a.pageState.retire()
	}
	attachMu.Unlock()
}

// BeginCEFPageActivation retires pending state for the prior renderer
// generation. Producers republish current snapshots as the new page loads.
func (s *Shell) BeginCEFPageActivation() {
	if s == nil || s.pageChannelRetired.Load() {
		return
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a != nil && a.shell == s {
		a.pageState.beginActivation()
	}
}

// FlushCEFPageState replays one current value of each state schema after the
// CEF renderer has validated the shell main frame. A second navigation can
// race this send; that generation's state is retained for its activation.
func (s *Shell) FlushCEFPageState() error {
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle == 0 {
		if s != nil && s.pageChannelRetired.Load() {
			return cefPageChannelClosedError("state replay")
		}
		return fmt.Errorf("shell: CEF PageChannel unavailable for state replay")
	}
	if s.pageChannelRetired.Load() {
		return cefPageChannelClosedError("state replay")
	}
	return a.pageState.flush(a.host, a.shellHandle, s.logReceipt)
}

// FlushCEFPageStateAfterLoad replays held state once the shell's main-frame
// document finished loading (cef_page_state.go flushForLoad). The load number is
// read here, in load-event order; the replay itself runs off the event stream.
func (s *Shell) FlushCEFPageStateAfterLoad() {
	if s == nil || s.pageChannelRetired.Load() {
		return
	}
	attachMu.Lock()
	a := attachment
	attachMu.Unlock()
	if a == nil || a.shell != s || a.shellHandle == 0 {
		return
	}
	load := a.pageState.loadGeneration()
	go func() {
		if err := a.pageState.flushForLoad(load, a.host, a.shellHandle, s.logReceipt); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			slog.Error("shell state replay after load failed", "effect", "window_page_may_show_stale_state",
				seam.LogKeyModule, string(seam.ModuleShell), "receipt", true,
				"cause_type", fmt.Sprintf("%T", err), "cause", err.Error())
		}
	}()
}
