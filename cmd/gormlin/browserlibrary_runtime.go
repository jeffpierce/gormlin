package main

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"

	cef "github.com/jeffpierce/gormlin/internal/browser/cef"
	browserlibrary "github.com/jeffpierce/gormlin/internal/browser/library"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func closedTabStates(tabs []seam.BrowserTab) []browserTabState {
	result := make([]browserTabState, 0, len(tabs))
	for _, tab := range tabs {
		result = append(result, browserTabState{ID: tab.ID, URL: tab.URL, Title: tab.Title, Loading: tab.Loading, Pinned: tab.Pinned})
	}
	return result
}

func (b *browserWiring) restoreSavedTabs(ctx context.Context, host *cef.Host, saved []seam.BrowserTab, activeID string) error {
	if len(saved) == 0 {
		return nil
	}
	b.presentationMu.Lock()
	defer b.presentationMu.Unlock()
	b.mu.Lock()
	rect, visible := b.stageRect, b.stageVisible
	b.mu.Unlock()
	renderer, source, err := b.resolveRendererRect(ctx, host, rect)
	if err != nil {
		return err
	}
	b.rememberRendererRect(renderer, source)
	for _, savedTab := range saved {
		if savedTab.ID == "" {
			return fmt.Errorf("browser wiring: saved tab has no id")
		}
		handle, err := host.CreateBrowser(savedTab.URL, renderer)
		if err != nil {
			return fmt.Errorf("browser wiring: restore tab %q: %w", savedTab.ID, err)
		}
		if err := host.Show(handle, false); err != nil {
			_ = host.Close(ctx, handle)
			return fmt.Errorf("browser wiring: hide restored tab %q: %w", savedTab.ID, err)
		}
		b.mu.Lock()
		b.tabs[handle] = &browserTabState{ID: savedTab.ID, Handle: handle, URL: savedTab.URL, Title: savedTab.Title, Loading: savedTab.Loading, Pinned: savedTab.Pinned}
		b.tabOrder = append(b.tabOrder, handle)
		b.mu.Unlock()
		b.logNativeVisibility(handle, savedTab.ID, "restore.hide", causeRestore, false)
	}
	b.mu.Lock()
	b.pinnedFirstLocked()
	b.mu.Unlock()
	if activeID == "" {
		return nil
	}
	b.mu.Lock()
	var active *browserTabState
	for _, tab := range b.tabs {
		if tab.ID == activeID {
			active = tab
			break
		}
	}
	old, oldID := b.activeHandle, b.activeTabID
	if active == nil || active.Handle == old {
		b.mu.Unlock()
		return nil
	}
	rect, visible = b.stageRect, b.stageVisible
	occlusions := cloneStageOcclusions(b.stageOcclusions)
	b.mu.Unlock()
	if err := host.Show(old, false); err != nil {
		return err
	}
	b.logNativeVisibility(old, oldID, "restore.previous_hide", causeRestore, false)
	if err := b.applyTabPresentation(active.Handle, rect, occlusions, visible); err != nil {
		_ = host.Show(old, visible)
		b.logNativeVisibility(old, oldID, "restore.rollback", causeRestore, visible)
		return err
	}
	b.logNativeVisibility(active.Handle, active.ID, "restore.show", causeRestore, visible)
	b.mu.Lock()
	b.activeHandle, b.activeTabID = active.Handle, active.ID
	b.url, b.title, b.loading = active.URL, active.Title, active.Loading
	b.mu.Unlock()
	return nil
}

// librarySaveFailing is true while the session save is failing, so only the transition is logged at ERROR.
var librarySaveFailing atomic.Bool

func (b *browserWiring) saveLibrary() error {
	if b.libraryStore == nil {
		return fmt.Errorf("browser library store unavailable")
	}
	// Serialize before capture, so an older capture cannot commit after a newer
	// close or navigation snapshot and undo the observed state.
	b.librarySaveMu.Lock()
	defer b.librarySaveMu.Unlock()
	b.mu.Lock()
	// Secure tabs, open or closed, and their answers never reach the layout:
	// only history (below) and the sealed cookie jar outlive them.
	snapshot := browserlibrary.Snapshot{History: append([]seam.BrowserHistoryEntry(nil), b.history...)}
	secureIDs := map[string]struct{}{}
	open := b.tabSnapshotsLocked()
	for _, tab := range open {
		if tab.Secure {
			secureIDs[tab.ID] = struct{}{}
		}
	}
	snapshot.Tabs, snapshot.ActiveID = persistableTabs(open, b.activeTabID)
	for _, tab := range b.closedTabs {
		if tab.Secure {
			secureIDs[tab.ID] = struct{}{}
			continue
		}
		snapshot.Closed = append(snapshot.Closed, seam.BrowserTab{ID: tab.ID, URL: tab.URL, Title: tab.Title, Loading: tab.Loading, Pinned: tab.Pinned})
	}
	for _, answer := range b.answers {
		if _, secure := secureIDs[answer.TabID]; !secure {
			snapshot.Answers = append(snapshot.Answers, answer)
		}
	}
	for id := range b.closedAnswers {
		snapshot.ClosedAnswers = append(snapshot.ClosedAnswers, id)
	}
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sessionErr := b.libraryStore.SaveSession(ctx, snapshot)
	// ERROR on the transition to failing, DEBUG on repeats (this saves on every tab change), INFO on recovery.
	if sessionErr == nil && librarySaveFailing.CompareAndSwap(true, false) {
		b.log.Info("browser library save recovered", "module", string(seam.ModuleBrowser))
	}
	if sessionErr != nil {
		level := slog.LevelDebug
		if librarySaveFailing.CompareAndSwap(false, true) {
			level = slog.LevelError
		}
		b.log.Log(context.Background(), level, "browser library save failed", "effect", "browser_session_not_saved_tabs_may_not_restore", "module", string(seam.ModuleBrowser), "error", sessionErr.Error())
	}
	// A history storage failure must not undo an independently committed answer.
	b.saveHistory(ctx, snapshot.History)
	return sessionErr
}
