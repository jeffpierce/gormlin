//go:build windows || darwin || linux

package cef

import (
	"fmt"
	"sync"
	"sync/atomic"
)

type shellEventObserver struct {
	handle  Handle
	fn      func(Event)
	queue   chan Event
	stop    chan struct{}
	once    sync.Once
	dropped atomic.Uint64
}

// ObserveShellEvents adds a non-stealing, bounded observer for one shell
// browser. It does not consume Host.Events(). The returned function removes
// this registration; the worker also ends when the host ends or handle closes.
func (h *Host) ObserveShellEvents(handle Handle, fn func(Event)) (func(), error) {
	if h == nil || fn == nil {
		return nil, fmt.Errorf("cef: shell event observer requires a host and callback")
	}
	context, err := h.ReadContext(handle)
	if err != nil || context.Context != ShellContext || !context.SameExpected ||
		context.SharesOtherStorage {
		return nil, fmt.Errorf("cef: event observer requires a live shell handle: handle=%d context=%+v error=%v",
			handle, context, err)
	}
	observer := &shellEventObserver{
		handle: handle, fn: fn, queue: make(chan Event, 64), stop: make(chan struct{}),
	}
	h.shellObserverMu.Lock()
	if h.shellObserver != nil {
		h.shellObserverMu.Unlock()
		return nil, fmt.Errorf("cef: a shell event observer is already registered")
	}
	h.shellObserver = observer
	h.shellObserverMu.Unlock()
	cancel := func() {
		h.shellObserverMu.Lock()
		if h.shellObserver == observer {
			h.shellObserver = nil
		}
		h.shellObserverMu.Unlock()
		observer.once.Do(func() { close(observer.stop) })
	}
	finish, admitted := h.life.shellObservers.retain(cancel)
	if !admitted {
		cancel()
		return nil, fmt.Errorf("cef: shell observers are retired")
	}
	go func() {
		defer finish()
		defer cancel()
		for {
			select {
			case event := <-observer.queue:
				if dropped := observer.dropped.Swap(0); dropped > 0 {
					h.log.Warn("cef.shell.observer_overflow", "effect", "shell_events_dropped", "module", moduleBrowser,
						"handle", handle, "dropped", dropped)
				}
				func() {
					defer func() {
						if recover() != nil {
							h.log.Error("cef.shell.observer_panic", "module", moduleBrowser, "cause", "observer_callback_panicked", "effect", "shell_event_not_delivered",
								"handle", handle)
						}
					}()
					observer.fn(event)
				}()
				if event.Kind == EventBeforeClose {
					return
				}
			case <-observer.stop:
				return
			case <-h.doneCh:
				return
			}
		}
	}()
	return cancel, nil
}

func (h *Host) offerShellEvent(ev Event) {
	// The Browser fan-out skips every shell-handle event (browserwiring.go),
	// so a shell event kind missing here is dropped with no consumer at all.
	contextMenu := (ev.Kind >= EventContextCopyImage && ev.Kind <= EventContextCopyLinkAddress) ||
		ev.Kind == EventShellContextMenuCommand || ev.Kind == EventShellContextMenuNotice
	switch {
	case contextMenu:
	case ev.Kind == EventAddress, ev.Kind == EventLoadStart, ev.Kind == EventLoadEnd,
		ev.Kind == EventLoadError, ev.Kind == EventRenderGone, ev.Kind == EventBeforeClose,
		ev.Kind == EventShellFocusRequested, ev.Kind == EventKeyboardReturn:
	default:
		return
	}
	h.shellObserverMu.Lock()
	observer := h.shellObserver
	if observer == nil || observer.handle != ev.Handle {
		h.shellObserverMu.Unlock()
		if contextMenu && ev.ContextKind == 2 {
			h.log.Warn("cef.context_menu.event", "module", moduleBrowser, "receipt", true,
				"handle", ev.Handle, "kind", ev.Kind.String(), "decision", "dropped",
				"cause", "no_shell_observer")
		}
		return
	}
	select {
	case observer.queue <- ev:
	default:
		observer.dropped.Add(1)
	}
	h.shellObserverMu.Unlock()
}
