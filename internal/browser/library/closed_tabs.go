package library

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/layoutfile"
	"github.com/jeffpierce/gormlin/internal/navredact"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// MaxClosedTabs is the runaway guard on the recently closed list. It is not a
// retention policy: a closed tab leaves the list when it is reopened, and only a
// list that has run away past this many entries loses its oldest, each named in
// a WARN receipt. See layoutfile.MaxClosedTabs.
const MaxClosedTabs = layoutfile.MaxClosedTabs

// CloseCauseNotRecorded is the close cause of a closed tab saved before
// closed_at and close_cause existed. Its close time was never observed, so its
// ClosedAt stays zero rather than being invented.
const CloseCauseNotRecorded = "not_recorded"

// Where a runaway-guard eviction happened, for its receipt.
const (
	ClosedTabEvictedAtClose = "close"         // a new close pushed the list past the guard
	ClosedTabEvictedAtLoad  = "startup_load"  // the saved file was already past the guard
	ClosedTabEvictedAtQueue = "session_queue" // a session snapshot arrived past the guard
)

// GuardClosedTabs applies the runaway guard to a newest-first closed list. It
// returns the newest MaxClosedTabs entries and the dropped remainder (newest
// first). Under the guard it returns closed unchanged and no remainder. kept is
// capacity-limited, so a later append never writes into the dropped entries.
func GuardClosedTabs[T any](closed []T) (kept, dropped []T) {
	if len(closed) <= MaxClosedTabs {
		return closed, nil
	}
	return closed[:MaxClosedTabs:MaxClosedTabs], append([]T(nil), closed[MaxClosedTabs:]...)
}

// LogClosedTabEvicted is the receipt for one closed tab the runaway guard
// dropped: it can no longer be reopened and is gone from window-layout.json.
// Every eviction gets its own receipt so each dropped tab is named. At close
// and queue it is the WARN. At startup load the loss has already happened and
// LogStartupGuardDrops carries the one ERROR, so each receipt there is INFO:
// every tab is named without paging once per tab.
func LogClosedTabEvicted(log *slog.Logger, where string, tab seam.BrowserTab) {
	if log == nil {
		log = slog.Default()
	}
	level := slog.LevelWarn
	if where == ClosedTabEvictedAtLoad {
		level = slog.LevelInfo
	}
	log.Log(context.Background(), level, "browser closed tab dropped by runaway guard", "module", string(seam.ModuleBrowser), "receipt", true,
		"where", where, "guard", MaxClosedTabs, "tab_id", tab.ID, "url", navredact.URL(tab.URL),
		"closed_at", closedAtField(tab.ClosedAt), "close_cause", tab.CloseCause, "effect", "closed_tab_not_reopenable")
}

// LogStartupGuardDrops is the one ERROR for a saved session that loaded past a
// runaway guard: the tabs it counts were in the file and are not restored. Each
// is named in its own INFO receipt.
func LogStartupGuardDrops(log *slog.Logger, openDropped, closedDropped int) {
	if openDropped == 0 && closedDropped == 0 {
		return
	}
	if log == nil {
		log = slog.Default()
	}
	log.Error("browser saved session loaded past runaway guard", "module", string(seam.ModuleBrowser), "receipt", true,
		"where", ClosedTabEvictedAtLoad, "open_tabs_not_restored", openDropped, "closed_tabs_not_restored", closedDropped,
		"open_guard", MaxOpenTabs, "closed_guard", MaxClosedTabs, "effect", "saved_tabs_not_restored")
}

func closedToLayout(closed []seam.BrowserTab) []layoutfile.ClosedTab {
	var out []layoutfile.ClosedTab
	for _, t := range closed {
		out = append(out, layoutfile.ClosedTab{
			Tab:      layoutfile.Tab{ID: t.ID, URL: t.URL, Title: t.Title, Pinned: t.Pinned, RestoreBasis: t.RestoreBasis},
			ClosedAt: t.ClosedAt, CloseCause: t.CloseCause,
		})
	}
	return out
}

// closedFromLayout reads saved closed tabs. An entry from a file older than
// the close fields gets CloseCauseNotRecorded; unrecorded counts them.
func closedFromLayout(in []layoutfile.ClosedTab) (out []seam.BrowserTab, unrecorded int) {
	out = make([]seam.BrowserTab, 0, len(in))
	for _, t := range in {
		cause := t.CloseCause
		if cause == "" {
			cause = CloseCauseNotRecorded
			unrecorded++
		}
		out = append(out, seam.BrowserTab{ID: t.ID, URL: t.URL, Title: t.Title, Pinned: t.Pinned,
			RestoreBasis: t.RestoreBasis, ClosedAt: t.ClosedAt, CloseCause: cause})
	}
	return out, unrecorded
}
