package main

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/dagcontrol"
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/heartbeat"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type windowStartup struct {
	computer          *computeruse.Service
	recovery          *shellRecovery
	harnessSecure     *harnessSecureProbe // harness_screenshot's secure-tab refusal (harness_screenshot.go)
	ctx               context.Context
	cancel            context.CancelCauseFunc
	d                 windowDeps
	startup           *providerhost.StartupSession
	providers         *providerhost.Resources
	bootstrapOptions  providerhost.BootstrapOptions // captured when providers opened; every bootstrap attempt uses it
	jobs              *jobcontrol.Authority
	jobFiles          *joblifecycle.Service
	dagStore          *dag.Store
	startupDAG        *dagcontrol.Service
	messageOwner      atomic.Pointer[message.Authority]
	registry          *tools.Registry
	store             *conversation.Store
	surface           conversationSurface
	objects           *objects.Store
	lanes             *bridge.Lanes
	sh                *shell.Shell
	gate              *bridge.StartupSession
	log               *slog.Logger
	heartbeatStore    *heartbeat.Store
	goalStore         *goals.Store
	startupGoals      *goalruntime.Runtime
	chatReady         *hostReady
	chatPaint         *browserPaintGate
	readyPostMu       sync.Mutex // preserves phase order for replaceable Ready on the page
	finalizeMu        sync.Mutex
	finalized         bool
	mu                sync.RWMutex
	normal            *windowNormal
	remote            *remoteView
	composition       *normalComposition   // retained partial graph; finalizeMu guards advancement
	compositionCancel context.CancelFunc   // w.mu; ends only the current attempt's waits
	closeWork         windowWorkCloseState // retained reversible work owner; application lifetime coordinator
	pendingClipboard  map[string]string
	published         bool
	publishedCh       chan struct{} // closed once, when the normal host is published
	publishOnce       sync.Once
	closing           bool
	workers           sync.WaitGroup
	reposts           sync.WaitGroup
	retireOnce        sync.Once
}

// The Stop route uses the same process-local attempt owner before and after Ready.
func (w *windowStartup) startupRecoveryStopOwner() seam.RecoveryStopAuthority {
	if owner := w.messageOwner.Load(); owner != nil {
		return owner
	}
	return nil
}

// The early reader always observes the current owner graph. Failed Open never
// freezes a nil provider pointer into the lifetime's page handler.
func (w *windowStartup) ReadProviderTopology(ctx context.Context) (seam.ProviderTopology, error) {
	w.mu.RLock()
	providers := w.providers
	w.mu.RUnlock()
	return providerhost.NewAdminReader(w.d.configAuthority, providers).ReadProviderTopology(ctx)
}

// Retain each completed stage, not just the all-or-nothing final result.
func (w *windowStartup) finalize(ctx context.Context) (err error) {
	w.finalizeMu.Lock()
	defer w.finalizeMu.Unlock()
	defer func() {
		if w.composition != nil {
			w.composition.err = err
		}
	}()
	if w.finalized {
		return nil
	}
	if err := w.compositionAdmission(ctx); err != nil {
		return err
	}
	ctx, cancel, err := w.beginCompositionAttempt(ctx)
	if err != nil {
		return err
	}
	defer cancel()
	d := w.d
	if w.composition == nil || w.composition.next == 0 {
		if err := w.d.startConfig(); err != nil {
			return err
		}
		snapshot, err := w.d.configAuthority.Read(ctx)
		if err != nil {
			return err
		}
		d.rev, d.cfg = snapshot, snapshot.Config
	}
	normal, err := w.composeNormal(ctx, d)
	if err != nil {
		return err
	}
	c := w.composition
	d = c.d
	// Bootstrap refreshes startup status on each automatic attempt. This is a
	// live readback, not owner construction, and must be current at publication.
	c.stage = "provider_readback"
	if err := w.compositionAdmission(ctx); err != nil {
		return err
	}
	if err := w.startup.MarkReady(ctx); err != nil {
		return err
	}
	c.stage = "normal_publication"
	if err := w.compositionAdmission(ctx); err != nil {
		return err
	}
	if w.d.flags.remoteListen != "" && normal.remoteStateClose == nil {
		normal.remoteStateClose, err = initRemoteState(&normal.deps)
		if err != nil {
			return err
		}
	}
	router, err := w.gate.Publish(normal.deps)
	if err != nil {
		return err
	}
	normal.router = router
	// Every source now reports into the hub; a change made before this point
	// is read once by each service that follows it.
	normal.stateHub.WakeAll()
	w.mu.Lock()
	w.published = true
	w.mu.Unlock()
	w.publishOnce.Do(func() { close(w.publishedCh) })
	w.finalized = true
	c.stage = "ready"
	w.log.Info("window receipt", "module", "cli", "receipt", true, "stage", "host-ready",
		"config_revision", d.rev.Revision, "bindings", len(normal.ready.Bindings),
		"conversation_id", string(d.standing.ConversationID), "endpoint_id", w.surface.Endpoint.EndpointID,
		"host_incarnation", normal.ready.HostIncarnation, "ready_reposted", false,
		"elapsed_ms_since_process_start", bootClock.sinceProcessStart().Milliseconds())
	if w.d.afterReady != nil {
		go w.d.afterReady()
	}
	if w.remote != nil {
		if err := w.remote.Publish(normal.deps, normal.ready); err != nil {
			w.log.Error("remote viewer dependency publication failed", "module", "bridge", "receipt", true,
				"cause", err, "effect", "phone viewer unavailable")
		}
	}
	w.repost()
	w.startAfterPublish(normal, c)
	return nil
}

func (w *windowStartup) repost() { w.repostState(false) }

// repostRetried is the startup loop's repost before it tries startup again
// (window_automatic_startup.go): the loop posts the state again after its
// next attempt, so each post here is one try (diag.WithRetry) and a failed
// one, here and on its CEF dispatch line, is INFO with its cause written at
// every level, not an ERROR. The final ready post keeps its ERROR.
func (w *windowStartup) repostRetried() { w.repostState(true) }

func (w *windowStartup) repostState(retried bool) {
	w.mu.Lock()
	if w.closing {
		w.mu.Unlock()
		return
	}
	w.reposts.Add(1)
	w.mu.Unlock()
	defer w.reposts.Done()
	w.readyPostMu.Lock()
	defer w.readyPostMu.Unlock()
	w.mu.RLock()
	normal, published, closing := w.normal, w.published, w.closing
	w.mu.RUnlock()
	if closing {
		return
	}
	if published {
		w.postNormal(normal)
		return
	}
	ctx := context.Background()
	if retried {
		var try *diag.RetryScope
		ctx, try = diag.WithRetry(ctx)
		defer try.Done()
	}
	if err := w.gate.PostStateContext(ctx, w.startup.Status()); err != nil {
		args := []any{"module", "bridge", "receipt", true, "cause_type", "page_state_post_failed", "cause", err.Error(), "effect", "page_shows_stale_startup_state"}
		if retried {
			diag.LogRetried(w.log, "startup state post failed", args...)
		} else {
			w.log.Error("startup state post failed", args...)
		}
	}
	w.postChatReady(ctx)
}

func (w *windowStartup) postNormal(normal *windowNormal) {
	if normal == nil || normal.router == nil {
		return
	}
	if err := normal.router.PostReady(normal.ready); err != nil {
		w.log.Error("window ready post failed", "module", "cli", "receipt", true,
			"stage", "host-ready", "cause_type", "page_state_post_failed", "cause", err.Error(), "effect", "page_does_not_receive_ready_state")
		// A page that cannot receive ready never reports a paint; do not hold the browser for one.
		normal.browser.noUI("ready post failed: " + err.Error())
	}
	attachConfigFileStatus(normal.router, w.log)
	normal.browser.RepostState()
}
