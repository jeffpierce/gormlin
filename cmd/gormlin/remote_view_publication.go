package main

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/hostwire"
)

const (
	remoteViewerWaitLimit   = 8
	remoteViewerWaitTimeout = 15 * time.Second
)

var (
	errRemoteViewClosed     = errors.New("remote view closed")
	errRemoteViewerWaitFull = errors.New("remote viewer wait capacity reached")
)

type remoteViewerDeps struct {
	deps  bridge.Deps
	ready hostReady
}

// Publish hands off the composed full viewer graph once. The caller owns the
// graph and keeps it alive until Close returns. The supplied values and any
// shared data they reference are read-only, as for a desktop router.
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
	// Each viewer supplies its own Endpoint after the host graph is available.
	if v.w.store == nil || deps.Authority == nil || deps.Store == nil || deps.Config == nil ||
		deps.Conversations == nil || deps.Journal == nil || deps.Lanes == nil || deps.StateFanout == nil {
		v.mu.Unlock()
		return errors.New("remote view requires full viewer dependencies")
	}
	v.full = &remoteViewerDeps{deps: deps, ready: ready}
	waiting := v.waiting
	close(v.published)
	v.mu.Unlock()
	v.w.log.Info("remote viewer dependencies published", "module", "bridge", "receipt", true,
		"host_incarnation", ready.HostIncarnation, "waiting", waiting,
		"ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	return nil
}

// Wait before Upgrade so net/http still owns peer disconnect detection. No
// endpoint, channel, or viewer exists until the full graph is available.
func (v *remoteView) awaitViewer(ctx context.Context) (full *remoteViewerDeps, err error) {
	v.mu.Lock()
	switch {
	case v.closing:
		v.mu.Unlock()
		return nil, errRemoteViewClosed
	case v.full != nil:
		full = v.full
		v.mu.Unlock()
		return full, ctx.Err()
	case v.waiting == remoteViewerWaitLimit:
		v.mu.Unlock()
		return nil, errRemoteViewerWaitFull
	}
	v.waiting++
	waiting := v.waiting
	v.mu.Unlock()

	start := time.Now()
	v.w.log.Debug("remote viewer waiting for dependencies", "module", "bridge",
		"waiting", waiting, "limit", remoteViewerWaitLimit, "timeout_ms", remoteViewerWaitTimeout.Milliseconds())
	defer func() {
		v.mu.Lock()
		v.waiting--
		v.mu.Unlock()
		v.w.log.Debug("remote viewer dependency wait ended", "module", "bridge",
			"elapsed_ms", time.Since(start).Milliseconds(), "cause", err)
	}()

	ctx, cancel := context.WithTimeout(ctx, remoteViewerWaitTimeout)
	defer cancel()
	select {
	case <-v.ctx.Done():
		return nil, errRemoteViewClosed
	case <-ctx.Done():
		return nil, ctx.Err()
	case <-v.published:
		return v.full, ctx.Err()
	}
}
