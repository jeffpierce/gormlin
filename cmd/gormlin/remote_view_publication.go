package main

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/hostwire"
)

var errRemoteViewClosed = errors.New("remote view closed")

type remoteViewerDeps struct {
	deps  bridge.Deps
	ready hostReady
}

// Publish makes normal routes available to connected viewers. The saved
// chat owner is available from the first connection, independently of this phase.
func (v *remoteView) Publish(deps bridge.Deps, ready hostReady) error {
	v.mu.Lock()
	if v.closing {
		v.mu.Unlock()
		return errRemoteViewClosed
	}
	if v.full != nil {
		v.mu.Unlock()
		return errors.New("remote viewer dependencies already published")
	}
	if ready.Schema != hostwire.SchemaHostReady || ready.HostIncarnation == "" || ready.ChatOnly {
		v.mu.Unlock()
		return errors.New("remote view requires full HostReady")
	}
	if v.w.chatReady == nil || ready.HostIncarnation != v.w.chatReady.HostIncarnation {
		v.mu.Unlock()
		return errors.New("remote view full readiness belongs to a different host")
	}
	if v.w.store == nil || deps.Authority == nil || deps.Store == nil || deps.Config == nil ||
		deps.Conversations == nil || deps.Journal == nil || deps.Lanes == nil || deps.StateFanout == nil {
		v.mu.Unlock()
		return errors.New("remote view requires full viewer dependencies")
	}
	v.full = &remoteViewerDeps{deps: deps, ready: ready}
	connected := len(v.sessions)
	close(v.published)
	v.mu.Unlock()
	v.w.log.Info("remote viewer dependencies published", "module", "bridge", "receipt", true,
		"host_incarnation", ready.HostIncarnation, "connected", connected,
		"ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	return nil
}

func (v *remoteView) normalViewerDeps() *remoteViewerDeps {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.full
}
