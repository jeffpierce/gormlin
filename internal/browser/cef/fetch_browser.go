//go:build windows || darwin || linux

package cef

/*
#include "shim.h"
*/
import "C"

import (
	"context"
	"fmt"
	"runtime"
	"sync"
)

// fetchEventBuffer bounds one session's undelivered events. A full buffer
// drops the event with a log line; load, error and close events are few, so
// only a popup or download storm can reach it.
const fetchEventBuffer = 16

// fetchRegistry maps live web_fetch handles to their sessions. It is
// package-level because exactly one Host runs per process (see activeHost).
var fetchRegistry = struct {
	mu       sync.Mutex
	sessions map[Handle]*FetchSession
}{sessions: map[Handle]*FetchSession{}}

// FetchSession is one windowless browser with its own in-memory request
// context. It shares no cookies, cache, logins or storage with the content
// or shell profile and persists nothing.
type FetchSession struct {
	host   *Host
	handle Handle
	events chan Event
	closed chan struct{} // closed when the native browser is destroyed
}

// OpenFetchBrowser creates a windowless browser that starts loading url. The
// native layer verifies its request context is neither profile's and is held
// in memory; otherwise the browser is closed and the cause returned.
func (h *Host) OpenFetchBrowser(ctx context.Context, url string) (*FetchSession, error) {
	return h.openWindowless(ctx, url, false)
}

// openWindowless creates the shared windowless, in-memory-context browser. An
// agent browser (headless browsing) additionally keeps its frame and takes
// input; a web_fetch browser does neither.
func (h *Host) openWindowless(ctx context.Context, url string, agent bool) (*FetchSession, error) {
	var s *FetchSession
	err := h.DoContext(ctx, func() error {
		u := utf16Units(url)
		var handle C.int
		if agent {
			handle = C.shim_create_agent_browser(u16ptr(u), C.int(len(u)))
		} else {
			handle = C.shim_create_fetch_browser(u16ptr(u), C.int(len(u)))
		}
		runtime.KeepAlive(u)
		if handle == 0 {
			return fmt.Errorf("cef: create fetch browser failed: cause=%s", C.GoString(C.shim_creation_error()))
		}
		s = &FetchSession{host: h, handle: Handle(handle), events: make(chan Event, fetchEventBuffer), closed: make(chan struct{})}
		fetchRegistry.mu.Lock()
		fetchRegistry.sessions[s.handle] = s
		fetchRegistry.mu.Unlock()
		return nil
	})
	if err != nil {
		return nil, err
	}
	h.log.Info("cef.fetch.opened", "module", moduleBrowser, "handle", s.handle, "agent", agent)
	return s, nil
}

// Events delivers this session's load, refusal, renderer and close events.
func (s *FetchSession) Events() <-chan Event { return s.events }

// Eval runs expression in the page's main frame and returns its string result
// with the renderer context that executed it. A non-nil expected pins the
// evaluation to that renderer context; a successor context is refused.
func (s *FetchSession) Eval(ctx context.Context, expected *ReadContext, expression string) (string, ReadContext, error) {
	res, err := s.host.ReadContextEval(ctx, s.handle, expected, expression)
	return res.Value, res.Context, err
}

// Close destroys the browser and waits for the native close to finish, or for
// ctx to end first. The Closed event is also delivered on Events.
func (s *FetchSession) Close(ctx context.Context) error {
	err := s.host.Do(func() error {
		C.shim_close_fetch_browser(C.int(s.handle))
		return nil
	})
	if err != nil {
		return err
	}
	select {
	case <-s.closed:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("cef: fetch browser %d close not confirmed: %w", s.handle, ctx.Err())
	}
}

func (h *Host) deliverFetchEvent(ev Event) {
	fetchRegistry.mu.Lock()
	s := fetchRegistry.sessions[ev.Handle]
	if ev.Kind == EventFetchClosed {
		delete(fetchRegistry.sessions, ev.Handle)
		if s != nil {
			close(s.closed)
		}
	}
	fetchRegistry.mu.Unlock()
	if s == nil {
		h.log.Warn("cef.fetch.event.unowned", "effect", "event_dropped", "module", moduleBrowser, "handle", ev.Handle, "kind", ev.Kind)
		return
	}
	select {
	case s.events <- ev:
	default:
		h.log.Warn("cef.fetch.event.dropped", "effect", "event_dropped_fetch_may_stall", "module", moduleBrowser, "handle", ev.Handle,
			"kind", ev.Kind, "cause", "session event buffer full")
	}
}
