package library

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/layoutfile"
	"github.com/jeffpierce/gormlin/internal/navredact"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MaxOpenTabs is the runaway guard on the saved open-tab list. It is not a
// limit on open tabs: the browser never refuses or closes a tab over it. Only
// a strip that has run away past this many tabs saves fewer than it holds, and
// each tab left out is named in a WARN receipt. See layoutfile.MaxOpenTabs.
const MaxOpenTabs = layoutfile.MaxOpenTabs

// Where an open tab was left out of the saved list, for its receipt.
const (
	OpenTabNotSavedAtQueue = "session_queue" // the live strip is past the guard
	OpenTabNotSavedAtLoad  = "startup_load"  // the saved file was already past the guard
)

// GuardOpenTabs applies the runaway guard to an open-tab strip. Under the
// guard it returns tabs unchanged and no remainder. Past it, kept is the first
// MaxOpenTabs tabs in strip order (pinned tabs lead the strip, so they are
// kept first), except that the active tab is always kept: when it sits past the
// guard it takes the last kept slot, and the tab it displaces is dropped
// instead. dropped is in strip order. Neither result shares the input's
// backing array.
func GuardOpenTabs(tabs []seam.BrowserTab, activeID string) (kept, dropped []seam.BrowserTab) {
	if len(tabs) <= MaxOpenTabs {
		return tabs, nil
	}
	active := -1
	if activeID != "" {
		for i := MaxOpenTabs; i < len(tabs); i++ {
			if tabs[i].ID == activeID {
				active = i
				break
			}
		}
	}
	if active < 0 {
		return append([]seam.BrowserTab(nil), tabs[:MaxOpenTabs]...), append([]seam.BrowserTab(nil), tabs[MaxOpenTabs:]...)
	}
	kept = make([]seam.BrowserTab, 0, MaxOpenTabs)
	kept = append(kept, tabs[:MaxOpenTabs-1]...)
	kept = append(kept, tabs[active])
	dropped = make([]seam.BrowserTab, 0, len(tabs)-MaxOpenTabs)
	for i := MaxOpenTabs - 1; i < len(tabs); i++ {
		if i != active {
			dropped = append(dropped, tabs[i])
		}
	}
	return kept, dropped
}

// LogOpenTabNotSaved is the receipt for one open tab the runaway guard left
// out of window-layout.json. At session_queue the tab is still open in this
// run but will not come back after a restart: a WARN. At startup_load it was in
// the saved file and is not restored; LogStartupGuardDrops carries the one
// ERROR, so this receipt is INFO. Every tab gets its own receipt so each one is
// named.
func LogOpenTabNotSaved(log *slog.Logger, where string, tab seam.BrowserTab) {
	if log == nil {
		log = slog.Default()
	}
	level, effect := slog.LevelWarn, "open_tab_not_restored_after_restart"
	if where == OpenTabNotSavedAtLoad {
		level, effect = slog.LevelInfo, "saved_open_tab_not_restored"
	}
	log.Log(context.Background(), level, "browser open tab left out of saved session by runaway guard", "module", string(seam.ModuleBrowser), "receipt", true,
		"where", where, "guard", MaxOpenTabs, "tab_id", tab.ID, "url", navredact.URL(tab.URL), "pinned", tab.Pinned,
		"effect", effect)
}
