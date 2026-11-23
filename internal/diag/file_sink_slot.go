package diag

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// FileSinkSlot keeps existing derived slog handlers attached to the current
// file generation. A replacement is fully prepared before Swap publishes it;
// Swap then drains and closes the previous generation.
type FileSinkSlot struct {
	updateMu sync.Mutex // serializes mutations; never acquired by logging or flush
	mu       sync.RWMutex
	sink     *FileSink
	retiring *FileSink // previous generation while Swap drains it (FlushBefore waits)
	format   string
	encoding uint64 // fences handlers prepared outside the publication lock
	path     string
	budget   int64
	maxAge   time.Duration
	dropped  atomic.Uint64
	desiredF string
	desiredP string
	err      string
	verbose  bool  // last state from the handler; every published sink gets it
	flushErr error // irreversible loss in a drained predecessor
}

type fileSinkView struct {
	slot *FileSinkSlot
	wrap func(slog.Handler) slog.Handler
}

func NewFileSinkSlot(initial *FileSink, format, path string) *FileSinkSlot {
	budget, maxAge := DefaultLogRetentionBudgetBytes, DefaultLogRetentionAge
	if initial != nil {
		budget, maxAge = initial.RetentionPolicy()
	}
	return &FileSinkSlot{sink: initial, format: format, path: path, budget: budget, maxAge: maxAge, desiredF: format, desiredP: path}
}

// Handler returns the permanent file-sink endpoint used in the diagnostic
// fan-out. Every view follows future swaps while retaining its attrs and groups.
func (s *FileSinkSlot) Handler() slog.Handler {
	return &fileSinkView{slot: s, wrap: func(h slog.Handler) slog.Handler { return h }}
}

func (h *fileSinkView) Enabled(ctx context.Context, level slog.Level) bool {
	h.slot.mu.RLock()
	active := h.slot.sink
	h.slot.mu.RUnlock()
	return active != nil && active.Enabled(ctx, level)
}
func (h *fileSinkView) Handle(ctx context.Context, record slog.Record) error {
	for {
		h.slot.mu.RLock()
		active, encoding := h.slot.sink, h.slot.encoding
		h.slot.mu.RUnlock()
		if active == nil {
			return nil
		}
		// WithAttrs may resolve user LogValuers. Never invoke them under slot.mu.
		handler := h.wrap(active)
		h.slot.mu.RLock()
		if active != h.slot.sink || encoding != h.slot.encoding {
			h.slot.mu.RUnlock()
			continue
		}
		err := handler.Handle(ctx, record) // bounded queue admission only
		h.slot.mu.RUnlock()
		return err
	}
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
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	s.mu.Lock()
	old := s.sink
	if old == next {
		s.mu.Unlock()
		return errors.New("diag: cannot swap a sink with itself")
	}
	if old != nil {
		s.dropped.Add(old.Dropped())
	}
	budget, maxAge := DefaultLogRetentionBudgetBytes, DefaultLogRetentionAge
	if next != nil {
		budget, maxAge = next.RetentionPolicy()
	}
	if next != nil {
		next.SetVerbose(s.verbose)
	}
	s.sink, s.format, s.path = next, format, path
	s.budget, s.maxAge = budget, maxAge
	s.desiredF, s.desiredP, s.err = format, path, ""
	s.retiring = old
	s.mu.Unlock()
	if old != nil {
		err := old.Close()
		s.mu.Lock()
		s.flushErr = firstError(s.flushErr, old.flushError())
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

// ChangeRetention updates the active sink's retention policy without replacing
// the writer generation. Success confirms pruning; a timeout leaves the
// observed policy readable while an already admitted prune finishes.
func (s *FileSinkSlot) ChangeRetention(format, path string, budgetBytes int64, maxAge time.Duration) error {
	if format != "json" && format != "text" {
		return errors.New("diag: unsupported file sink format")
	}
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	s.mu.RLock()
	active, activePath := s.sink, s.path
	s.mu.RUnlock()
	if active == nil || activePath != path {
		return errors.New("diag: active file sink cannot change retention at this path")
	}
	err := active.UpdateRetention(budgetBytes, maxAge)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.budget, s.maxAge = active.RetentionPolicy()
	if err != nil {
		s.err = err.Error()
		return err
	}
	if s.format != format {
		active.setFormat(format)
		s.encoding++
	}
	s.format = format
	s.desiredF, s.desiredP, s.err = format, path, ""
	return nil
}

// CurrentRetention reports the configured policy for the active slot.
func (s *FileSinkSlot) CurrentRetention() (budgetBytes int64, maxAge time.Duration) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if s.sink != nil {
		return s.sink.RetentionPolicy()
	}
	return s.budget, s.maxAge
}

// RuntimeError reports the active sink's retained write or rotation failure.
func (s *FileSinkSlot) RuntimeError() string {
	s.mu.RLock()
	active := s.sink
	s.mu.RUnlock()
	if active != nil {
		if err := active.storedError(); err != nil {
			return err.Error()
		}
	}
	return ""
}

// ChangeFormat changes only the active file's encoder. The slot write lock
// orders queued records before later records encoded with the new format.
func (s *FileSinkSlot) ChangeFormat(format, path string) error {
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sink == nil || s.path != path {
		return errors.New("diag: active file sink cannot change format at this path")
	}
	if format != "json" && format != "text" {
		return errors.New("diag: unsupported file sink format")
	}
	s.sink.setFormat(format)
	s.encoding++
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
	s.updateMu.Lock()
	defer s.updateMu.Unlock()
	s.mu.Lock()
	active := s.sink
	s.sink = nil
	s.retiring = active
	s.mu.Unlock()
	if active == nil {
		return nil
	}
	s.dropped.Add(active.Dropped())
	err := active.Close()
	s.mu.Lock()
	s.flushErr = firstError(s.flushErr, active.flushError())
	s.retiring = nil
	s.mu.Unlock()
	return err
}

// SetVerbose records whether logging is verbose and tells the active sink; a
// later Swap hands the same state to its replacement.
func (s *FileSinkSlot) SetVerbose(verbose bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.verbose = verbose
	if s.sink != nil {
		s.sink.SetVerbose(verbose)
	}
}
