package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/shell"
	"github.com/jeffpierce/gormlin/internal/tools"
	browsertools "github.com/jeffpierce/gormlin/internal/tools/browser"
	"github.com/jeffpierce/gormlin/internal/tools/webfetch"
)

func (b *browserWiring) Start(ctx context.Context, reg *tools.Registry, dataRoot, standingID, homepage string) error {
	if b.gate.EngineMissing {
		b.mu.Lock()
		b.reason = ErrCodeBrowserEngineMissing + ": " + b.gate.Reason
		b.mu.Unlock()
		b.log.Warn("browser wiring degraded", "effect", "browser_unavailable_until_engine_is_present", "module", string(seam.ModuleBrowser), "receipt", true,
			"stage", "browser-wiring", "engine_missing", true, "reason", b.gate.Reason)
		b.postState()
		return nil
	}
	var saved browserlibrary.Snapshot
	historyLoadStarted := time.Now()
	if b.libraryStore != nil {
		loaded, loadErr := b.libraryStore.Load(ctx)
		if loadErr != nil {
			return b.startFailed("The Browser did not start: its saved tabs or bookmarks could not be read.",
				fmt.Errorf("browser wiring: load browser library: %w", loadErr))
		}
		saved = loaded
		if saved.BookmarksTruncated || saved.HistoryTruncated {
			b.log.Warn("browser library list truncated", "effect", "bookmarks_or_history_beyond_the_limit_not_loaded", "cause", "list_limit_reached", "module", string(seam.ModuleBrowser), "receipt", true,
				"bookmarks_truncated", saved.BookmarksTruncated, "history_truncated", saved.HistoryTruncated)
		}
	} else {
		saved.HistoryReadError = fmt.Errorf("browser history store unavailable")
	}

	host, handle, attached := b.sh.BrowserChild()
	if !attached {
		err := &ErrBrowserEngineMissing{Code: ErrCodeBrowserEngineMissing,
			Reason: "CEF Views Browser surface is unavailable after shell startup"}
		b.mu.Lock()
		b.reason = err.Error()
		b.mu.Unlock()
		b.log.Error("browser wiring missing CEF view", "effect", "browser_unavailable", "module", string(seam.ModuleBrowser),
			"receipt", true, "stage", "browser-wiring", "error", err)
		b.postState()
		return fmt.Errorf("browser wiring: %w", err)
	}

	b.adapter = &cefBrowserHost{
		host:         host,
		handle:       handle,
		events:       make(chan browsertools.HostEvent, 128),
		activeHandle: func() cef.Handle { b.mu.Lock(); defer b.mu.Unlock(); return b.activeHandle },
		guard:        b.guardHandleRead,
	}
	initial := seam.BrowserTab{ID: string(seam.NewOpaqueID()), URL: "about:blank", Title: "New tab"}
	if len(saved.Tabs) > 0 {
		initial = saved.Tabs[0]
	}
	b.mu.Lock()
	b.targetID = string(seam.NewOpaqueID())
	b.generation++
	b.tabs = map[cef.Handle]*browserTabState{}
	b.tabOrder = []cef.Handle{handle}
	b.activeHandle = handle
	b.activeTabID = initial.ID
	b.tabs[handle] = &browserTabState{ID: initial.ID, Handle: handle, URL: initial.URL, Title: initial.Title, Loading: initial.Loading, Pinned: initial.Pinned}
	b.url, b.title, b.loading = initial.URL, initial.Title, initial.Loading
	b.history, b.bookmarks, b.closedTabs = saved.History, saved.Bookmarks, closedTabStates(saved.Closed)
	b.historyStatus = initialHistoryStatus(saved, b.libraryStore != nil)
	b.answers = append([]seam.BrowserAnswerReference(nil), saved.Answers...)
	b.closedAnswers = make(map[string]struct{}, len(saved.ClosedAnswers))
	for _, id := range saved.ClosedAnswers {
		b.closedAnswers[id] = struct{}{}
	}
	b.mu.Unlock()
	b.logHistoryOutcome("initial_load", historyLoadStarted, saved.HistoryReadError)
	b.startPageRuleMirror(ctx, host) // Chromium holds only what the stored rules allow
	if err := host.RequestStageRemeasure(); err != nil {
		b.log.Warn("browser initial geometry remeasure unavailable", "effect", "page_view_size_set_on_next_remeasure", "module", "browser", "cause", err)
	}

	// Registration mirrors toolwiring.go's stamp: policy first inside the
	// family's Dispatch, origin supplied here because the dispatch context
	// (internal/message toolloop) carries no provenance of its own.
	family := &browsertools.Family{
		AdmitMutation:    b.admitBrowserMutation,
		ReadHostSnapshot: b.readHostSnapshot,
		Navigation:       b.issueNavigation,
		NewTab:           b.newToolTab,
		ListTabs:         b.listToolTabs,
		SwitchTab:        b.switchToolTab,
		CloseTab:         b.closeToolTab,
		AnswerDialog:     b.answerToolDialog,
		Host:             b.adapter,
		DOM:              cefDOM{hostAdapter: b.adapter, wiring: b},
		Objects:          &objects.Store{Root: filepath.Join(dataRoot, "objects")},
		Policy:           tools.TierPolicy{},
		GuardTarget:      b.guardAgentTarget,
	}
	if err := b.startOwnership(ctx); err != nil {
		return b.startFailed("The Browser did not start: its input ownership could not be set up.", err)
	}
	if err := b.ensureRendererViewport(ctx, handle); err != nil {
		b.log.Warn("browser initial renderer viewport unavailable", "effect", "page_view_size_set_on_next_stage_or_mutation", "module", "browser", "cause", err, "retry", "stage_or_mutation")
	}
	// WebMCP comes up before any family is registered or any page loads.
	if err := b.startWebMCP(ctx, reg, host); err != nil {
		return b.startFailed("The Browser did not start: its page tools (WebMCP) could not be set up.", err)
	}
	origin := tools.Origin{Kind: "local-gui", ID: standingID}
	// Spawned children and DAG workers browse in an invisible browser of their
	// own (headless_pool.go); everything else drives the operator's browser.
	headless := newHeadlessBrowsers(host, b, family.Objects, b.log)
	reg.MustMountFamily(tools.BrowserFamily, tools.Member{Def: browsertools.FamilyDefinition(), Handler: func(callCtx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		callCtx = tools.WithOriginFallback(callCtx, origin)
		if usesHeadlessBrowser(tools.ExecutionContextFrom(callCtx)) {
			return headless.Dispatch(callCtx, call)
		}
		return family.Dispatch(callCtx, call)
	}})
	// web_fetch loads pages in its own windowless browser on this same CEF host
	// (isolated in-memory profile); it registers wherever the browser engine does.
	fetchHandler := webfetch.Handler(cefFetchOpener{host: host, log: b.log}, func(ctx context.Context, agent, rawURL string) error {
		if b.egress == nil {
			return errors.New("egress: no guard is wired, so the destination cannot be checked")
		}
		return b.egress.CheckURL(ctx, agent, rawURL)
	})
	reg.MustMountFamily(tools.BrowserFamily, tools.Member{Implicit: "fetch_page", Def: webfetch.Definition(), Handler: func(callCtx context.Context, call tools.ToolCall) (tools.ToolResult, error) {
		return fetchHandler(tools.WithOriginFallback(callCtx, origin), call)
	}})

	fanoutCtx, cancel := context.WithCancel(ctx)
	b.stopFanout = cancel
	go b.fanout(fanoutCtx, host)
	// A quit that asked the pages and was cancelled reconciles the tabs it closed.
	go b.watchQuitCancelled(fanoutCtx, host)
	b.startSecureBrowsing(host, dataRoot) // reach gate; sessions load the sealed jar (browsersecure_session.go)
	var remainingTabs []seam.BrowserTab
	if len(saved.Tabs) > 0 {
		remainingTabs = saved.Tabs[1:]
	}
	if err := b.restoreSavedTabs(ctx, host, remainingTabs, saved.ActiveID); err != nil {
		cancel()
		return b.startFailed("The Browser did not start: a saved tab could not be restored.", err)
	}
	navigationURL := homepage
	if len(saved.Tabs) > 0 {
		navigationURL = saved.Tabs[0].URL
	}
	if navigationURL != "" {
		// The app shell remains on its own document; this navigation seeds the
		// embedded Browser surface from the same durable config authority that
		// Admin edits. The event fan-out is live before Navigate so readback
		// observes the real CEF address/loading transitions.
		if err := host.Navigate(handle, navigationURL); err != nil {
			cancel()
			return b.startFailed("The Browser did not start: its first page could not be opened.",
				fmt.Errorf("browser wiring: homepage navigation: %w", err))
		}
		// Address/loading state comes from CEF callbacks. Do not overwrite a
		// newer callback or the restored active tab with this command's URL.
		attrs := []any{"module", string(seam.ModuleBrowser), "receipt", true,
			"configured_homepage", shell.RedactNavigationURL(homepage),
			"navigation_url", shell.RedactNavigationURL(navigationURL), "restored", len(saved.Tabs) > 0}
		if len(saved.Tabs) > 0 {
			attrs = append(attrs, restoreBasisAttrs(saved.Tabs[0])...)
		}
		b.log.Info("browser initial navigation issued", attrs...)
	}

	b.libraryStore.BeginTabPersistence() // saved tabs are restored; the layout may now follow the live list
	b.mu.Lock()
	b.attached = true
	stageVisible := b.stageVisible
	b.mu.Unlock()
	// Restore shell focus only after every saved CEF tab has been created and
	// hidden; restoring tabs can take focus from the shell view.
	if !stageVisible {
		if err := b.sh.FocusInitialCEFShell(ctx); err != nil {
			b.log.Warn("browser initial shell focus unavailable", "effect", "page_view_may_hold_focus", "module", string(seam.ModuleBrowser),
				"receipt", true, "reason", err.Error())
		}
	} else {
		b.log.Info("browser initial shell focus skipped", "module", string(seam.ModuleBrowser),
			"receipt", true, "reason", "browser_surface_already_visible")
	}
	b.log.Info("browser wiring ready", "module", string(seam.ModuleBrowser), "receipt", true,
		"stage", "browser-wiring", "engine_missing", false, "tool", browsertools.FamilyName)
	b.postState()
	b.saveLibrary()
	return nil
}

// startFailed shows the operator why Start stopped: the posted state carries
// reason, and err goes back to the caller's receipt (window_normal_browser.go).
func (b *browserWiring) startFailed(reason string, err error) error {
	b.mu.Lock()
	b.attached, b.reason = false, reason
	b.mu.Unlock()
	b.postState()
	return err
}

// readHostSnapshot samples host-owned browser state and ownership separately
// from the renderer's DOM evaluation. It deliberately makes no document link.
func (b *browserWiring) readHostSnapshot() browsertools.ReadHostSnapshot {
	b.mu.Lock()
	targetID, generation := b.targetID, b.generation
	observation := b.observationLocked()
	presentation := browsertools.ReadPresentation{
		ObservedAt:            time.Now().UTC().Format(time.RFC3339Nano),
		StageRequestedVisible: b.stageVisible, LastStageApplyVisible: b.surfaceVisible,
		StageRect:          browsertools.Rect{X: float64(b.stageRect.X), Y: float64(b.stageRect.Y), Width: float64(b.stageRect.W), Height: float64(b.stageRect.H)},
		RendererRect:       browsertools.Rect{X: float64(b.rendererRect.X), Y: float64(b.rendererRect.Y), Width: float64(b.rendererRect.W), Height: float64(b.rendererRect.H)},
		RendererRectSource: b.rendererRectSource,
	}
	b.mu.Unlock()
	ownership := b.ownerSnapshot()
	return browsertools.ReadHostSnapshot{
		TargetID: targetID, ControllerGeneration: generation, ObservedAt: time.Now().UTC(),
		BrowserObservation: observation, Ownership: ownership,
		Presentation:   &presentation,
		DOMAssociation: "not_correlated", Consistency: "separately_observed_non_atomic_host_state",
	}
}
