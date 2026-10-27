package library

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fill replays history.jsonl once; later lines for an id replace earlier ones.
func (s *Store) fill() error {
	if s.hist.loaded {
		return nil
	}
	byID := map[string]seam.BrowserHistoryEntry{}
	err := s.ledger.Homes().Files.ReadJSONL(historyFile, func(line []byte) error {
		var r historyRecord
		if err := json.Unmarshal(line, &r); err != nil {
			return historyError("read.row", err)
		}
		if r.ID == "" || r.URL == "" || r.ObservedAt.IsZero() {
			return historyError("read.row", fmt.Errorf("line has no observed identity"))
		}
		byID[r.ID] = seam.BrowserHistoryEntry{ID: r.ID, URL: r.URL, Title: r.Title, ObservedAt: r.ObservedAt}
		return nil
	})
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		var he *HistoryError
		if errors.As(err, &he) {
			return err
		}
		return historyError("read.query", err)
	}
	s.hist.byID, s.hist.loaded = byID, true
	return nil
}

func (s *Store) LoadHistory(_ context.Context) ([]seam.BrowserHistoryEntry, error) {
	if err := s.usable("browser history"); err != nil {
		return nil, err
	}
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	if err := s.fill(); err != nil {
		return nil, err
	}
	out := make([]seam.BrowserHistoryEntry, 0, len(s.hist.byID))
	for _, e := range s.hist.byID {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool {
		if !out[i].ObservedAt.Equal(out[j].ObservedAt) {
			return out[i].ObservedAt.Before(out[j].ObservedAt)
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// SaveHistory never deletes entries absent from a caller's snapshot. It appends
// a line only for a new entry or a changed title; an id seen again with a
// different url or time is an identity conflict.
func (s *Store) SaveHistory(_ context.Context, entries []seam.BrowserHistoryEntry) error {
	if err := s.usable("browser history"); err != nil {
		return err
	}
	s.hist.mu.Lock()
	defer s.hist.mu.Unlock()
	if err := s.fill(); err != nil {
		return err
	}
	for _, e := range entries {
		if e.ID == "" || e.URL == "" || e.ObservedAt.IsZero() {
			return fmt.Errorf("browser history: invalid observed identity")
		}
		prior, ok := s.hist.byID[e.ID]
		if ok && (prior.URL != e.URL || !prior.ObservedAt.Equal(e.ObservedAt)) {
			return fmt.Errorf("browser history: observed identity conflict")
		}
		if ok && prior.Title == e.Title {
			continue
		}
		rec := historyRecord{ID: e.ID, URL: e.URL, Title: e.Title, ObservedAt: e.ObservedAt.UTC()}
		if err := s.ledger.Homes().Files.AppendJSONL(historyFile, rec); err != nil {
			return historyError("write.row", err)
		}
		s.hist.byID[e.ID] = e
	}
	return nil
}
