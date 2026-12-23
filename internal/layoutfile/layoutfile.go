// Package layoutfile owns window-layout.json: the window geometry (written by
// internal/shell) and the open browser tabs (written by internal/browser/library)
// share this one file. Every change is a read-modify-write under one
// per-path lock, so neither writer can erase the other's fields, and the file
// is replaced whole through internal/filestore.
package layoutfile

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

const (
	Version = 1
	// MaxOpenTabs is a runaway guard on the saved open-tab list, not a limit on
	// how many tabs can be open: ordinary use never reaches it. A tab past it
	// stays open in the running browser; the library leaves it out of the saved
	// list and names it in a WARN receipt (internal/browser/library.GuardOpenTabs).
	// A write over it is an error, so nothing here drops a tab silently; a read
	// over it still loads, and the library trims it with the same receipt.
	MaxOpenTabs = 10000
	// MaxClosedTabs is a runaway guard on the recently closed list, not a
	// retention policy: ordinary use never reaches it. The browser trims to it
	// where the list grows and names every entry it drops in a WARN receipt
	// (internal/browser/library.GuardClosedTabs). A write over it is an error,
	// so nothing here drops an entry silently; a read over it still loads, and
	// the library trims it with the same receipt.
	MaxClosedTabs = 10000
)

// Tab is one saved browser tab, in strip order.
type Tab struct {
	ID     string `json:"id"`
	URL    string `json:"url"`
	Title  string `json:"title"`
	Pinned bool   `json:"pinned,omitempty"`
	// RestoreBasis says where URL came from: "current" (the page itself),
	// "last_get" (the tab's last GET-reached page, because the current entry was
	// reached by POST) or "homepage". Empty in files older than the field.
	RestoreBasis string `json:"restore_basis,omitempty"`
}

// ClosedTab is one recently closed tab, newest first in Layout.ClosedTabs.
// ClosedAt and CloseCause are absent in files written before the fields; the
// library reads such an entry as CloseCause "not_recorded" and leaves ClosedAt
// zero, because the close time was never observed.
type ClosedTab struct {
	Tab
	// ClosedAt is when the tab left the strip (UTC).
	ClosedAt time.Time `json:"closed_at,omitzero"`
	// CloseCause is who or what closed it: "operator_close", "agent_request",
	// a host cause such as "app_link_popup", or "unrequested_native_close" when
	// the page or the native window closed it without a request.
	CloseCause string `json:"close_cause,omitempty"`
}

// Layout is the whole file. Width/Height of zero mean no geometry was saved yet.
type Layout struct {
	Version     int    `json:"version"`
	X           int32  `json:"x"`
	Y           int32  `json:"y"`
	Width       int32  `json:"width"`
	Height      int32  `json:"height"`
	Maximized   bool   `json:"maximized"`
	Tabs        []Tab  `json:"tabs,omitempty"`
	ActiveTabID string `json:"active_tab_id,omitempty"`
	// ClosedTabs (newest first), Answers and ClosedAnswers are the browser
	// session that outlives a restart; see internal/browser/library.
	ClosedTabs    []ClosedTab `json:"closed_tabs,omitempty"`
	Answers       []Answer    `json:"answers,omitempty"`
	ClosedAnswers []string    `json:"closed_answers,omitempty"`
}

// Answer is one retained Browser answer reference. The answer text itself
// stays in the conversation transcript.
type Answer struct {
	ID             string    `json:"id"`
	TabID          string    `json:"tab_id"`
	ConversationID string    `json:"conversation_id"`
	RequestID      string    `json:"request_id"`
	OperationID    string    `json:"operation_id"`
	ObservedURL    string    `json:"observed_url"`
	State          string    `json:"state"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// File is the single accessor for one layout path.
type File struct {
	mu            sync.Mutex
	repairPending bool
	store         *filestore.Store
	name          string
	path          string
}

var (
	registryMu sync.Mutex
	registry   = map[string]*File{}
)

// Open returns the shared File for an absolute path; every caller for the same
// path gets the same lock.
func Open(path string) (*File, error) {
	clean := filepath.Clean(path)
	registryMu.Lock()
	defer registryMu.Unlock()
	if f, ok := registry[clean]; ok {
		return f, nil
	}
	store, err := filestore.New(filepath.Dir(clean), slog.Default())
	if err != nil {
		return nil, fmt.Errorf("layout file %q: %w", path, err)
	}
	f := &File{store: store, name: filepath.Base(clean), path: clean}
	registry[clean] = f
	return f, nil
}

// Read returns the saved layout; found is false when no file exists yet.
func (f *File) Read() (l Layout, found bool, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.readLocked()
}

func (f *File) readLocked() (Layout, bool, error) {
	var l Layout
	err := f.store.ReadJSON(f.name, &l)
	if errors.Is(err, os.ErrNotExist) {
		return Layout{Version: Version}, false, nil
	}
	if err != nil {
		return Layout{}, false, err
	}
	if l.Version == Version {
		f.filterSavedTabs(&l)
	}
	if err := l.validate(nil); err != nil {
		return Layout{}, false, fmt.Errorf("%s: %w", f.path, err)
	}
	return l, true, nil
}

// Update applies fn to the current layout and replaces the file whole.
func (f *File) Update(fn func(*Layout)) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	l, _, err := f.readLocked()
	if err != nil {
		return err
	}
	onDisk := l
	fn(&l)
	l.Version = Version
	if err := l.validate(&onDisk); err != nil {
		return fmt.Errorf("%s: %w", f.path, err)
	}
	if f.repairPending {
		// WriteJSON replaces the file, so a link retains the exact original bytes.
		backup := f.path + ".bak"
		for n := 1; ; n++ {
			err := os.Link(f.path, backup)
			if err == nil {
				break
			}
			if !errors.Is(err, os.ErrExist) {
				return fmt.Errorf("preserve damaged layout before replacement: %w", err)
			}
			src, err := os.Stat(f.path)
			if err != nil {
				return err
			}
			dst, err := os.Lstat(backup)
			if err != nil {
				return err
			}
			if os.SameFile(src, dst) {
				break
			} // Retry after a failed write.
			backup = fmt.Sprintf("%s.bak.%d", f.path, n)
		}
	}
	if err := f.store.WriteJSON(f.name, l); err != nil {
		return err
	}
	f.repairPending = false
	return nil
}

// validate checks a layout; onDisk is the file an Update started from, nil for
// a read. Both runaway guards are enforced on write only: a file already over
// one still loads, so its geometry and the other list are not lost to it, and
// the library trims the over-guard list with a receipt per entry. No count
// fails a read. A write that leaves a list as it was on disk (a geometry-only
// update while the browser's repair save of that list is still queued) keeps
// it as it is: the guards are on writers that set the list, and refusing here
// would only fail the geometry.
func (l Layout) validate(onDisk *Layout) error {
	write := onDisk != nil
	if l.Version != Version {
		return fmt.Errorf("unsupported layout version %d", l.Version)
	}
	if write && len(l.Tabs) > MaxOpenTabs && !sameList(l.Tabs, onDisk.Tabs) {
		return fmt.Errorf("%d open tabs is over the %d-entry runaway guard; the browser names each tab it leaves out before a write", len(l.Tabs), MaxOpenTabs)
	}
	if write && len(l.ClosedTabs) > MaxClosedTabs && !sameList(l.ClosedTabs, onDisk.ClosedTabs) {
		return fmt.Errorf("%d closed tabs is over the %d-entry runaway guard; the browser trims and names entries before a write", len(l.ClosedTabs), MaxClosedTabs)
	}
	for i, t := range l.Tabs {
		if t.ID == "" || t.URL == "" {
			return fmt.Errorf("saved tab %d has no id or url", i)
		}
	}
	return nil
}

// sameList reports whether an Update left a list exactly as it read it: the
// same backing array and length.
func sameList[T any](a, b []T) bool {
	return len(a) == len(b) && (len(a) == 0 || &a[0] == &b[0])
}

// Repeated reads (including Update's read) report the damage only once.
func (f *File) filterSavedTabs(l *Layout) {
	kept := l.Tabs[:0]
	missingID, missingURL := 0, 0
	for _, tab := range l.Tabs {
		if tab.ID == "" {
			missingID++
		}
		if tab.URL == "" {
			missingURL++
		}
		if tab.ID != "" && tab.URL != "" {
			kept = append(kept, tab)
		}
	}
	skipped := len(l.Tabs) - len(kept)
	if skipped > 0 && !f.repairPending {
		slog.Warn("layout skipped unusable saved tabs", "path", f.path, "skipped", skipped, "missing_id", missingID, "missing_url", missingURL)
	}
	f.repairPending = skipped > 0
	clear(l.Tabs[len(kept):])
	l.Tabs = kept
}
