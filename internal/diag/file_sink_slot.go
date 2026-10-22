package diag

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
)

// FileSinkSlot keeps existing derived slog handlers attached to the current
// file generation. A replacement is fully prepared before Swap publishes it;
// Swap then drains and closes the previous generation.
type FileSinkSlot struct {
	mu       sync.RWMutex
	sink     *FileSink
	retiring *FileSink // previous generation while Swap drains it (FlushBefore waits)
	format   string
	path     string
	dropped  atomic.Uint64
	desiredF string
	desiredP string
	err      string
}

type fileSinkView struct {
	slot *FileSinkSlot
	wrap func(slog.Handler) slog.Handler
}

func NewFileSinkSlot(initial *FileSink, format, path string) *FileSinkSlot {
	return &FileSinkSlot{sink: initial, format: format, path: path, desiredF: format, desiredP: path}
}

// Handler returns the permanent file-sink endpoint used in the diagnostic
// fan-out. Every view follows future swaps while retaining its attrs and groups.
func (s *FileSinkSlot) Handler() slog.Handler {
	return &fileSinkView{slot: s, wrap: func(h slog.Handler) slog.Handler { return h }}
}

func (h *fileSinkView) Enabled(ctx context.Context, level slog.Level) bool {
	h.slot.mu.RLock()
	defer h.slot.mu.RUnlock()
	return h.slot.sink != nil && h.wrap(h.slot.sink).Enabled(ctx, level)
}
func (h *fileSinkView) Handle(ctx context.Context, record slog.Record) error {
	h.slot.mu.RLock()
	defer h.slot.mu.RUnlock()
	if h.slot.sink == nil {
		return nil
	}
	return h.wrap(h.slot.sink).Handle(ctx, record)
}
func (h *fileSinkView) WithAttrs(attrs []slog.Attr) slog.Handler {
	parent := h.wrap
	copied := append([]slog.Attr(nil), attrs...)
	return &fileSinkView{slot: h.slot, wrap: func(base slog.Handler) slog.Handler {
		return parent(base).WithAttrs(copied)
	}}
}
func (h *fileSinkView) WithGroup(name string) slog.Handler {
	parent := h.wrap
	return &fileSinkView{slot: h.slot, wrap: func(base slog.Handler) slog.Handler {
		return parent(base).WithGroup(name)
	}}
}

// Swap activates a prepared file sink and returns its drained predecessor.
func (s *FileSinkSlot) Swap(next *FileSink, format, path string) error {
	s.mu.Lock()
	old := s.sink
	if old != nil {
		s.dropped.Add(old.Dropped())
	}
	s.sink, s.format, s.path = next, format, path
	s.desiredF, s.desiredP, s.err = format, path, ""
	s.retiring = old
	s.mu.Unlock()
	if old != nil {
		err := old.Close()
		s.mu.Lock()
		if s.retiring == old {
			s.retiring = nil
		}
		if err != nil {
			s.err = err.Error()
		}
		s.mu.Unlock()
		return err
	}
	return nil
}

// ChangeFormat changes only the active file's encoder. The slot write lock
// orders queued records before later records encoded with the new format.
func (s *FileSinkSlot) ChangeFormat(format, path string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sink == nil || s.path != path {
		return errors.New("diag: active file sink cannot change format at this path")
	}
	if format != "json" && format != "text" {
		return errors.New("diag: unsupported file sink format")
	}
	s.sink.setFormat(format)
	s.format, s.desiredF, s.desiredP, s.err = format, format, path, ""
	return nil
}

// NoteFailure records the saved intent and preparation error without disturbing
// the active sink. Error text is bounded by the caller to its causal summary.
func (s *FileSinkSlot) NoteFailure(format, path string, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.desiredF, s.desiredP = format, path
	if err == nil {
		s.err = ""
	} else {
		s.err = err.Error()
	}
}

func (s *FileSinkSlot) State() (desiredFormat, desiredPath, observedFormat, observedPath, cause string) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.desiredF, s.desiredP, s.format, s.path, s.err
}
func (s *FileSinkSlot) Dropped() uint64 {
	s.mu.RLock()
	active := s.sink
	s.mu.RUnlock()
	if active != nil {
		return s.dropped.Load() + active.Dropped()
	}
	return s.dropped.Load()
}
func (s *FileSinkSlot) Close() error {
	s.mu.Lock()
	active := s.sink
	s.sink = nil
	s.mu.Unlock()
	if active == nil {
		return nil
	}
	s.dropped.Add(active.Dropped())
	return active.Close()
}
