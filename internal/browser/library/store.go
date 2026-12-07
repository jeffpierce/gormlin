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
	homes                 *homes.Homes
	mem                   *memory
	hist                  historyCache
	pal                   *palaceLink
	tabs                  *tabPersister // window-layout.json copy of the tab list; nil without a data root
	tabPersistenceErr     error         // retained constructor failure when no tab persister could be opened
	tabPersistenceEnabled bool          // guarded by mem.mu, including a failed initial open
	tabPersistenceChanged chan struct{}
	tabOpening            bool
	tabOpenMu             sync.Mutex // serializes open attempts only; never the session state/writer
	// marks holds a bookmark lookup and the write that depends on it together,
	// so a repeated bookmark key cannot save the same address twice.
	marks sync.Mutex
	// tabsLoaded is set once the saved tabs have seeded memory.
	tabsLoaded bool
}

type memory struct {
	mu                    sync.Mutex
	tabs                  []seam.BrowserTab
	closed                []seam.BrowserTab
	activeID              string
	latestSessionRevision SessionRevision
	answers               []seam.BrowserAnswerReference
	closes                map[string]struct{}
	palace                map[string]*answerPalaceRow // key: principal|answer
	forwards              []AnswerForwardLink
	// reportedEvictions holds the closed-tab IDs the QueueSession backstop has
	// already named, so a caller that keeps resending them is not re-paged.
	reportedEvictions map[string]struct{}
	// openNotSaved is the set of open-tab IDs the open-tab runaway guard left
	// out of the last queued session. A tab is named when it enters the set,
	// not on every save that keeps it out, and named again if it leaves the set
	// and is later left out again.
	openNotSaved map[string]struct{}
}

func NewStore(l *homes.Homes, p Palace) *Store {
	m := &memory{closes: map[string]struct{}{}, palace: map[string]*answerPalaceRow{}}
	st := &Store{homes: l, mem: m, pal: &palaceLink{p: p}, tabPersistenceChanged: make(chan struct{})}
	if l != nil && l.Files != nil {
		p, err := newTabPersister(l.Files.Root())
		if err != nil {
			st.tabPersistenceErr = fmt.Errorf("browser session persistence unavailable: %w", err)
			slog.Default().Error("browser tab persistence unavailable", "effect", "tabs_not_remembered_across_restart", "module", "browser", "cause", err)
		} else {
			st.tabs = p
		}
	} else {
		st.tabPersistenceErr = fmt.Errorf("browser session persistence unavailable: no data root")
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
			"active", saved.activeID, "closed_tabs", len(saved.closed), "closed_tabs_close_not_recorded", saved.unrecordedClosed,
			"answers", len(saved.answers), "closed_answers", len(saved.closedAnswers))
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

// QueueSession keeps tabs and answer references in process, applies the
// monotonic answer close fence, and queues a cloned layout snapshot. The
// returned revision records queue acceptance, not durable persistence.
func (s *Store) QueueSession(ctx context.Context, snapshot Snapshot) (SessionRevision, error) {
	if err := s.usable("browser library"); err != nil {
		return 0, err
	}
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
	}
	for order, tab := range snapshot.Tabs {
		if tab.ID == "" {
			return 0, fmt.Errorf("browser library: tab %d has no id", order)
		}
	}
	for order, tab := range snapshot.Closed {
		if tab.ID == "" {
			return 0, fmt.Errorf("browser library: closed tab %d has no id", order)
		}
	}
	for _, id := range snapshot.ClosedAnswers {
		if id == "" {
			return 0, fmt.Errorf("browser library: empty answer close id")
		}
	}
	for _, a := range snapshot.Answers {
		if a.ID == "" || a.TabID == "" || a.ConversationID == "" || a.RequestID == "" || a.OperationID == "" || a.ObservedURL == "" || a.State == "" || a.CreatedAt.IsZero() || a.UpdatedAt.IsZero() {
			return 0, fmt.Errorf("browser library: invalid answer reference")
		}
	}
	m := s.mem
	m.mu.Lock()
	if ctx != nil {
		if err := ctx.Err(); err != nil {
			m.mu.Unlock()
			return 0, err
		}
	}
	m.tabs = append([]seam.BrowserTab(nil), snapshot.Tabs...)
	// Open tabs stay whole in memory; the runaway guard only shapes the saved
	// image (sessionToLayout). Name each tab newly left out of it here.
	_, openDropped := GuardOpenTabs(m.tabs, snapshot.ActiveID)
	var openNewlyDropped []seam.BrowserTab
	var openNotSaved map[string]struct{}
	for _, tab := range openDropped {
		if openNotSaved == nil {
			openNotSaved = make(map[string]struct{}, len(openDropped))
		}
		openNotSaved[tab.ID] = struct{}{}
		if _, seen := m.openNotSaved[tab.ID]; !seen {
			openNewlyDropped = append(openNewlyDropped, tab)
		}
	}
	m.openNotSaved = openNotSaved
	// The browser applies the runaway guard where its list grows; this is the
	// backstop for a snapshot that still arrives past it. Each dropped tab is
	// named once, not on every later save that repeats it.
	closed, dropped := GuardClosedTabs(snapshot.Closed)
	m.closed = append([]seam.BrowserTab(nil), closed...)
	var newlyDropped []seam.BrowserTab
	if len(dropped) == 0 {
		m.reportedEvictions = nil
	}
	for _, tab := range dropped {
		if _, seen := m.reportedEvictions[tab.ID]; seen {
			continue
		}
		if m.reportedEvictions == nil {
			m.reportedEvictions = map[string]struct{}{}
		}
		m.reportedEvictions[tab.ID] = struct{}{}
		newlyDropped = append(newlyDropped, tab)
	}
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
	m.latestSessionRevision++
	revision := m.latestSessionRevision
	var err error
	if s.tabs == nil {
		err = s.tabPersistenceErr
		if err == nil {
			err = fmt.Errorf("browser session persistence unavailable")
		}
		s.tabChangedLocked()
	} else {
		// Keep revision allocation and enqueue order under m.mu. Enqueue only
		// updates bounded persister state; file IO belongs to its worker.
		s.tabs.queueSession(revision, sessionToLayout(m.tabs, m.activeID, m.closed, m.answers, m.closes))
	}
	tabCount, answerCount, persistenceAvailable := len(m.tabs), len(m.answers), s.tabs != nil
	m.mu.Unlock()
	for _, tab := range openNewlyDropped {
		LogOpenTabNotSaved(slog.Default(), OpenTabNotSavedAtQueue, tab)
	}
	for _, tab := range newlyDropped {
		LogClosedTabEvicted(slog.Default(), ClosedTabEvictedAtQueue, tab)
	}
	slog.Default().Debug("browser library session queued", "module", "browser", "revision", revision,
		"tabs", tabCount, "tabs_not_saved_by_guard", len(openDropped), "answers", answerCount, "persistence_available", persistenceAvailable)
	return revision, err
}

// SaveSession is the queue-acceptance compatibility wrapper. Its nil result
// means the snapshot was accepted by the Store, not that disk persistence has
// completed. History is saved separately by SaveHistory.
func (s *Store) SaveSession(ctx context.Context, snapshot Snapshot) error {
	_, err := s.QueueSession(ctx, snapshot)
	return err
}
