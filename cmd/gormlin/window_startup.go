package main

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/joblifecycle"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/bridge"
	"github.com/jeffpierce/gormlin/internal/computeruse"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobcontrol"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/providerhost"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type windowStartup struct {
	computer         *computeruse.Service
	harnessSecure    *harnessSecureProbe // harness_screenshot's secure-tab refusal (harness_screenshot.go)
	ctx              context.Context
	cancel           context.CancelCauseFunc
	d                windowDeps
	startup          *providerhost.StartupSession
	providers        *providerhost.Resources
	bootstrapOptions providerhost.BootstrapOptions // captured when providers opened; every bootstrap attempt uses it
	jobs             *jobcontrol.Authority
	jobFiles         *joblifecycle.Service
	registry         *tools.Registry
	store            *conversation.Store
	surface          conversationSurface
	objects          *objects.Store
	lanes            *bridge.Lanes
	sh               *shell.Shell
	gate             *bridge.StartupSession
	log              *slog.Logger
	finalizeMu       sync.Mutex
	finalized        bool
	mu               sync.RWMutex
	normal           *windowNormal
	pendingClipboard map[string]string
	published        bool
	publishedCh      chan struct{} // closed once, when the normal host is published
	publishOnce      sync.Once
	closing          bool
	workers          sync.WaitGroup
	reposts          sync.WaitGroup
	retireOnce       sync.Once
}

// The early reader always observes the current owner graph. Failed Open never
// freezes a nil provider pointer into the lifetime's page handler.
func (w *windowStartup) ReadProviderTopology(ctx context.Context) (seam.ProviderTopology, error) {
	w.mu.RLock()
	providers := w.providers
	w.mu.RUnlock()
	return providerhost.NewAdminReader(w.d.configAuthority, providers).ReadProviderTopology(ctx)
}

// Retain successful composition across a later publication/readback failure.
// Only a completed finalization is remembered; failures remain retryable.
func (w *windowStartup) finalize(ctx context.Context) error {
	w.finalizeMu.Lock()
	defer w.finalizeMu.Unlock()
	if w.finalized {
		return nil
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := w.d.startConfig(); err != nil {
		return err
	}
	snapshot, err := w.d.configAuthority.Read(ctx)
	if err != nil {
		return err
	}
	d := w.d
	d.rev, d.cfg = snapshot, snapshot.Config
	w.mu.RLock()
	normal := w.normal
	w.mu.RUnlock()
	if normal == nil {
		normal, err = w.composeNormal(ctx, d)
		if err != nil {
			return err
		}
		w.mu.Lock()
		w.normal = normal
		w.mu.Unlock()
	}
	if err := w.startup.MarkReady(ctx); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	router, err := w.gate.Publish(normal.deps)
	if err != nil {
		return err
	}
	normal.router = router
	w.mu.Lock()
	w.published = true
	w.mu.Unlock()
	w.publishOnce.Do(func() { close(w.publishedCh) })
	w.finalized = true
	w.log.Info("window receipt", "module", "cli", "receipt", true, "stage", "host-ready",
		"config_revision", snapshot.Revision, "bindings", len(normal.ready.Bindings),
		"conversation_id", string(d.standing.ConversationID), "ready_reposted", false)
	w.postNormal(normal)
	return nil
}

func (w *windowStartup) repost() {
	w.mu.Lock()
	if w.closing {
		w.mu.Unlock()
		return
	}
	w.reposts.Add(1)
	normal, published := w.normal, w.published
	w.mu.Unlock()
	defer w.reposts.Done()
	if published {
		w.postNormal(normal)
		return
	}
	if err := w.gate.PostState(w.startup.Status()); err != nil {
		w.log.Error("startup state post failed", "module", "bridge", "receipt", true, "cause_type", "page_state_post_failed", "cause", err.Error(), "effect", "page_shows_stale_startup_state")
	}
}

func (w *windowStartup) postNormal(normal *windowNormal) {
	if normal == nil || normal.router == nil {
		return
	}
	if err := normal.router.PostReady(normal.ready); err != nil {
		w.log.Error("window ready post failed", "module", "cli", "receipt", true,
			"stage", "host-ready", "cause_type", "page_state_post_failed", "cause", err.Error(), "effect", "page_does_not_receive_ready_state")
	}
	attachConfigFileStatus(normal.router, w.log)
	normal.browser.RepostState()
}
