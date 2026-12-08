package library

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/layoutfile"
)

// layoutWriteInterval bounds the write rate of the saved tab list.
const layoutWriteInterval = time.Second

const layoutFileName = "window-layout.json"

// tabPersister is the saved copy of the in-process tab list. Store memory is
// the authority; this mirrors the latest queued session into window-layout.json
// without holding the Store or persister mutex across file IO.
type tabPersister struct {
	mu      sync.Mutex
	file    *layoutfile.File
	enabled bool // false until startup has restored the saved tabs

	pending           *queuedSessionLayout
	latestRevision    SessionRevision
	persistedRevision SessionRevision
	inFlight          SessionRevision
	lastAttemptAt     time.Time
	attempts          uint64
	lastAttemptRev    SessionRevision
	lastAttemptErr    error
	lastErrorRev      SessionRevision
	lastErr           error

	workerStarted bool
	force         bool
	wake          chan struct{}
	changed       chan struct{}
}

type queuedSessionLayout struct {
	revision SessionRevision
	layout   layoutfile.Layout
}

func newTabPersister(dataRoot string) (*tabPersister, error) {
	file, err := layoutfile.Open(filepath.Join(dataRoot, layoutFileName))
	if err != nil {
		return nil, err
	}
	return &tabPersister{
		file: file, wake: make(chan struct{}, 1), changed: make(chan struct{}),
	}, nil
}

// loadSaved reads the browser session saved by an earlier run.
func (p *tabPersister) loadSaved() (savedSession, error) {
	l, _, err := p.file.Read()
	if err != nil {
		return savedSession{}, fmt.Errorf("read saved browser tabs: %w", err)
	}
	saved := sessionFromLayout(l)
	open, openDropped := GuardOpenTabs(saved.tabs, saved.activeID)
	saved.tabs = open
	kept, dropped := GuardClosedTabs(saved.closed)
	LogStartupGuardDrops(slog.Default(), len(openDropped), len(dropped))
	for _, tab := range openDropped {
		LogOpenTabNotSaved(slog.Default(), OpenTabNotSavedAtLoad, tab)
	}
	for _, tab := range dropped {
		LogClosedTabEvicted(slog.Default(), ClosedTabEvictedAtLoad, tab)
	}
	saved.closed = kept
	return saved, nil
}

// BeginTabPersistence turns on writing. Startup calls it after the saved tabs
// are restored, so a half-restored list never replaces the saved one.
func (s *Store) BeginTabPersistence() {
	if s == nil || s.mem == nil {
		return
	}
	// Calls that arrive during startup update Store memory but are held behind
	// this gate. Replace any pre-enable snapshot with the fully restored current
	// memory before the worker can begin writing it.
	s.mem.mu.Lock()
	s.tabPersistenceEnabled = true
	p := s.tabs
	if p == nil {
		s.tabChangedLocked()
		s.mem.mu.Unlock()
		return
	}
	p.mu.Lock()
	p.enabled = true
	start := !p.workerStarted
	if start {
		p.workerStarted = true
	}
	p.signalChangedLocked()
	p.mu.Unlock()
	var omitted []sessionOmission
	if start && s.mem.latestSessionRevision > 0 {
		var image layoutfile.Layout
		image, omitted = s.mem.sessionImageLocked()
		p.queueSession(s.mem.latestSessionRevision, image)
	}
	s.mem.mu.Unlock()
	logSessionOmissions(omitted)
	if start {
		go p.writeLoop()
	}
}

func (p *tabPersister) signalChangedLocked() {
	close(p.changed)
	p.changed = make(chan struct{})
}

func (p *tabPersister) signalWake() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}
