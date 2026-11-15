package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The browser wiring owns this cursor for its lifetime. Waiting, cancellation,
// Retry and Stay never replace completed registrations or the event consumer.
type browserStartupState struct {
	mu                 sync.Mutex
	next               int
	stage              string
	attempt            uint64
	err                error
	saved              browserlibrary.Snapshot
	historyLoadStarted time.Time
	host               *cef.Host
	handle             cef.Handle
	key                cef.BrowserKey
	navigation         *cef.DispatchTicket
	installCloseSafe   func()
}

func (b *browserWiring) Start(ctx context.Context, reg *tools.Registry, dataRoot, standingID, homepage string) error {
	return b.StartAttempt(ctx, ctx, reg, dataRoot, standingID, homepage)
}

func (b *browserWiring) StartAttempt(ctx, lifetime context.Context, reg *tools.Registry, dataRoot, standingID, homepage string) error {
	state := &b.startupState
	state.mu.Lock()
	defer state.mu.Unlock()
	if b.gate.EngineMissing {
		b.mu.Lock()
		b.reason = ErrCodeBrowserEngineMissing + ": " + b.gate.Reason
		b.mu.Unlock()
		b.log.Warn("browser wiring degraded", "effect", "browser_unavailable_until_engine_is_present", "module", string(seam.ModuleBrowser), "receipt", true,
			"stage", "browser-wiring", "engine_missing", true, "reason", b.gate.Reason)
		b.postState()
		return nil
	}
	steps := []struct {
		name string
		run  func() error
	}{
		{"library", func() error { return b.loadStartupLibrary(ctx) }},
		{"attachment", func() error { return b.attachStartupBrowser(lifetime) }},
		{"page_rules", func() error { return b.startPageRuleMirror(lifetime, state.host) }},
		{"ownership", func() error { return b.startOwnership(lifetime) }},
		{"viewport", func() error {
			if err := b.ensureRendererViewport(ctx, state.handle); err != nil {
				b.log.Warn("browser initial renderer viewport unavailable", "effect", "page_view_size_set_on_next_stage_or_mutation", "module", "browser", "cause", err, "retry", "stage_or_mutation")
			}
			return nil
		}},
		{"webmcp", func() error { return b.startWebMCP(lifetime, reg, state.host) }},
		{"tools", func() error { return b.registerStartupBrowserTools(reg, dataRoot, standingID) }},
		{"close_safe_route", func() error {
			if state.installCloseSafe != nil {
				state.installCloseSafe()
			}
			return nil
		}},
		{"observers", func() error {
			fanoutCtx, cancel := context.WithCancel(lifetime)
			b.stopFanout = cancel
			b.fanoutDone = make(chan struct{})
			var observers sync.WaitGroup
			observers.Add(2)
			go func() { defer observers.Done(); b.fanout(fanoutCtx, state.host) }()
			go func() { defer observers.Done(); b.watchQuitCancelled(fanoutCtx, state.host) }()
			go func() { observers.Wait(); close(b.fanoutDone) }()
			b.startSecureBrowsing(state.host, dataRoot)
			return nil
		}},
		{"restore_tabs", func() error {
			var remaining []seam.BrowserTab
			if len(state.saved.Tabs) > 0 {
				remaining = state.saved.Tabs[1:]
			}
			return b.restoreSavedTabs(ctx, state.host, remaining, state.saved.ActiveID)
		}},
		{"initial_navigation", func() error { return b.navigateStartupBrowser(ctx, homepage) }},
		{"ready", func() error { return b.finishStartupBrowser(ctx, lifetime) }},
	}
	state.attempt++
	for state.next < len(steps) {
		step := steps[state.next]
		state.stage = step.name
		err := ctx.Err()
		if err == nil {
			err = lifetime.Err()
		}
		if err == nil {
			err = step.run()
		}
		if err != nil {
			state.err = fmt.Errorf("browser startup %s: %w", step.name, err)
			b.log.Warn("browser startup retained", "module", "browser", "receipt", true,
				"stage", step.name, "attempt", state.attempt, "cause", err,
				"effect", "same_browser_owners_retained_for_retry_or_shutdown")
			reason := "The Browser could not finish " + browserStartupDescription(step.name) + ". Retrying automatically."
			if errors.Is(err, context.Canceled) {
				reason = "Browser startup is paused. Its current work is retained for retry."
			}
			return b.startFailed(reason, state.err)
		}
		state.next++
		state.err = nil
	}
	return nil
}

func browserStartupDescription(stage string) string {
	switch stage {
	case "library":
		return "reading saved tabs and bookmarks"
	case "attachment":
		return "attaching its page surface"
	case "ownership":
		return "setting up input ownership"
	case "page_rules":
		return "applying saved page permissions"
	case "viewport":
		return "setting up page geometry"
	case "webmcp":
		return "setting up page tools"
	case "tools":
		return "registering browser tools"
	case "close_safe_route":
		return "connecting close and dialog controls"
	case "observers":
		return "starting page observation"
	case "restore_tabs":
		return "restoring saved tabs"
	case "initial_navigation":
		return "opening its first page"
	default:
		return "startup"
	}
}

func (b *browserWiring) startupStage() string {
	b.startupState.mu.Lock()
	defer b.startupState.mu.Unlock()
	return b.startupState.stage
}
