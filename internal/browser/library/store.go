package library

import (
	"context"
	"fmt"
	"log/slog"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type Snapshot struct {
	Tabs      []seam.BrowserTab
	Closed    []seam.BrowserTab
	ActiveID  string
	History   []seam.BrowserHistoryEntry
	Bookmarks []seam.BrowserBookmark
	Answers   []seam.BrowserAnswerReference
	// HistoryReadError does not invalidate the independently loaded session.
	HistoryReadError error
	// The Palace holds more bookmarks or history than the declared page.
	BookmarksTruncated, HistoryTruncated bool
	ClosedAnswers                        []string
}

// Store keeps the browser library. Bookmarks and history are Palace memories
// in the "bookmarks" and "history" databases; the session is held in process and
// mirrored into window-layout.json (tabs_layout.go): the open tabs, their order,
// the active tab, the recently closed tabs, the answer references and the answer
// close fences. The next run's first Load restores them. Palace-save intents and
// forward links stay in process.
// A running Gormlin constructs exactly one Store (cmd/gormlin browser
// ownership) and hands that instance to every reader: a second Store would
// hold a second, empty session.
type Store struct {
	homes *homes.Homes
	mem   *memory
	hist  historyCache
	pal   *palaceLink
	tabs  *tabPersister // window-layout.json copy of the tab list; nil without a data root
	// marks holds a bookmark lookup and the write that depends on it together,
	// so a repeated bookmark key cannot save the same address twice.
	marks sync.Mutex
	// tabsLoaded is set once the saved tabs have seeded memory.
	tabsLoaded bool
}

type memory struct {
	mu       sync.Mutex
	tabs     []seam.BrowserTab
	closed   []seam.BrowserTab
	activeID string
	answers  []seam.BrowserAnswerReference
	closes   map[string]struct{}
	palace   map[string]*answerPalaceRow // key: principal|answer
	forwards []AnswerForwardLink
}

func NewStore(l *homes.Homes, p Palace) *Store {
	m := &memory{closes: map[string]struct{}{}, palace: map[string]*answerPalaceRow{}}
	st := &Store{homes: l, mem: m, pal: &palaceLink{p: p}}
	if l != nil && l.Files != nil {
		p, err := newTabPersister(l.Files.Root())
		if err != nil {
			slog.Default().Error("browser tab persistence unavailable", "effect", "tabs_not_remembered_across_restart", "module", "browser", "cause", err)
		} else {
			st.tabs = p
		}
	}
	return st
}

func (s *Store) usable(what string) error {
	if s == nil || s.homes == nil || s.mem == nil {
		return fmt.Errorf("%s: store unavailable", what)
	}
	return nil
}

func (s *Store) Load(ctx context.Context) (Snapshot, error) {
	if err := s.usable("browser library"); err != nil {
		return Snapshot{}, err
	}
	var out Snapshot
	s.mem.mu.Lock()
	if !s.tabsLoaded && s.tabs != nil {
		saved, err := s.tabs.loadSaved()
		if err != nil {
			s.mem.mu.Unlock()
			return Snapshot{}, err
		}
		s.tabsLoaded = true
		if len(saved.tabs) > 0 {
			s.mem.tabs, s.mem.activeID = saved.tabs, saved.activeID
		}
		s.mem.closed, s.mem.answers = saved.closed, saved.answers
		for _, id := range saved.closedAnswers {
			s.mem.closes[id] = struct{}{}
		}
		slog.Default().Info("browser session loaded from window layout", "module", "browser", "tabs", len(saved.tabs),
			"active", saved.activeID, "closed_tabs", len(saved.closed), "answers", len(saved.answers), "closed_answers", len(saved.closedAnswers))
	}
	out.Tabs = append([]seam.BrowserTab(nil), s.mem.tabs...)
	out.Closed = append([]seam.BrowserTab(nil), s.mem.closed...)
	out.ActiveID = s.mem.activeID
	out.Answers = append([]seam.BrowserAnswerReference(nil), s.mem.answers...)
	for id := range s.mem.closes {
		out.ClosedAnswers = append(out.ClosedAnswers, id)
	}
	s.mem.mu.Unlock()
	sort.Strings(out.ClosedAnswers)
	history, historyTruncated, err := s.LoadHistory(ctx)
	if err != nil {
		out.HistoryReadError = err
	} else {
		out.History, out.HistoryTruncated = history, historyTruncated
	}
	marks, marksTruncated, err := s.loadBookmarks(ctx)
	if err != nil {
		return Snapshot{}, err
	}
	out.Bookmarks, out.BookmarksTruncated = marks, marksTruncated
	return out, nil
}

// SaveSession keeps tabs and answer references in process and applies the monotonic answer close fence. History is saved
// separately by SaveHistory.
func (s *Store) SaveSession(_ context.Context, snapshot Snapshot) error {
	if err := s.usable("browser library"); err != nil {
		return err
	}
	for order, tab := range snapshot.Tabs {
		if tab.ID == "" {
			return fmt.Errorf("browser library: tab %d has no id", order)
		}
	}
	for order, tab := range snapshot.Closed {
		if tab.ID == "" {
			return fmt.Errorf("browser library: closed tab %d has no id", order)
		}
	}
	for _, id := range snapshot.ClosedAnswers {
		if id == "" {
			return fmt.Errorf("browser library: empty answer close id")
		}
	}
	for _, a := range snapshot.Answers {
		if a.ID == "" || a.TabID == "" || a.ConversationID == "" || a.RequestID == "" || a.OperationID == "" || a.ObservedURL == "" || a.State == "" || a.CreatedAt.IsZero() || a.UpdatedAt.IsZero() {
			return fmt.Errorf("browser library: invalid answer reference")
		}
	}
	m := s.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	m.tabs = append([]seam.BrowserTab(nil), snapshot.Tabs...)
	m.closed = append([]seam.BrowserTab(nil), snapshot.Closed...)
	m.activeID = snapshot.ActiveID
	for _, id := range snapshot.ClosedAnswers {
		m.closes[id] = struct{}{}
	}
	m.answers = nil
	for _, a := range snapshot.Answers {
		if _, closed := m.closes[a.ID]; !closed {
			m.answers = append(m.answers, a)
		}
	}
	s.tabs.queueTabs(sessionToLayout(m.tabs, m.activeID, m.closed, m.answers, m.closes))
	slog.Default().Debug("browser library session saved", "module", "browser", "tabs", len(m.tabs), "answers", len(m.answers))
	return nil
}
