package library

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/layoutfile"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// layoutWriteInterval bounds the write rate of the saved tab list.
const layoutWriteInterval = time.Second

const layoutFileName = "window-layout.json"

// tabPersister is the saved copy of the in-process tab list. The Store's memory
// stays the single authority; this only mirrors it into window-layout.json,
// at most once per layoutWriteInterval, and once more on Flush.
type tabPersister struct {
	mu      sync.Mutex
	file    *layoutfile.File
	enabled bool // false until startup has restored the saved tabs
	pending *layoutfile.Layout
	last    time.Time
	timer   *time.Timer
}

func newTabPersister(dataRoot string) (*tabPersister, error) {
	file, err := layoutfile.Open(filepath.Join(dataRoot, layoutFileName))
	if err != nil {
		return nil, err
	}
	return &tabPersister{file: file}, nil
}

// loadSavedTabs reads the tabs saved by an earlier run.
func (p *tabPersister) loadSavedTabs() ([]seam.BrowserTab, string, error) {
	l, _, err := p.file.Read()
	if err != nil {
		return nil, "", fmt.Errorf("read saved browser tabs: %w", err)
	}
	tabs := make([]seam.BrowserTab, 0, len(l.Tabs))
	for _, t := range l.Tabs {
		tabs = append(tabs, seam.BrowserTab{ID: t.ID, URL: t.URL, Title: t.Title, Pinned: t.Pinned})
	}
	return tabs, l.ActiveTabID, nil
}

// BeginTabPersistence turns on writing. Startup calls it after the saved tabs
// are restored, so a half-restored list never replaces the saved one.
func (s *Store) BeginTabPersistence() {
	if s == nil || s.tabs == nil {
		return
	}
	p := s.tabs
	p.mu.Lock()
	p.enabled = true
	p.mu.Unlock()
}

// queueTabs records the latest tab list and writes it now, or when the rate
// bound allows.
func (p *tabPersister) queueTabs(tabs []seam.BrowserTab, activeID string) {
	if p == nil {
		return
	}
	l := layoutfile.Layout{ActiveTabID: activeID}
	for _, t := range tabs {
		l.Tabs = append(l.Tabs, layoutfile.Tab{ID: t.ID, URL: t.URL, Title: t.Title, Pinned: t.Pinned})
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.enabled {
		return
	}
	p.pending = &l
	if p.timer != nil {
		return // a write is already scheduled and will take this newer list
	}
	wait := layoutWriteInterval - time.Since(p.last)
	if wait <= 0 {
		p.writeLocked("immediate")
		return
	}
	p.timer = time.AfterFunc(wait, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.timer = nil
		p.writeLocked("coalesced")
	})
}

// FlushTabs writes any pending tab list now. Shutdown calls it once.
func (s *Store) FlushTabs() error {
	if s == nil || s.tabs == nil {
		return nil
	}
	p := s.tabs
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.timer != nil {
		p.timer.Stop()
		p.timer = nil
	}
	return p.writeLocked("shutdown")
}

func (p *tabPersister) writeLocked(why string) error {
	if p.pending == nil {
		return nil
	}
	l := p.pending
	p.pending = nil
	p.last = time.Now()
	err := p.file.Update(func(cur *layoutfile.Layout) {
		cur.Tabs, cur.ActiveTabID = l.Tabs, l.ActiveTabID
	})
	if err != nil {
		slog.Default().Warn("browser tabs layout save failed", "module", "browser", "why", why, "tabs", len(l.Tabs), "cause", err)
		return err
	}
	slog.Default().Debug("browser tabs layout saved", "module", "browser", "why", why, "tabs", len(l.Tabs), "active", l.ActiveTabID)
	return nil
}
