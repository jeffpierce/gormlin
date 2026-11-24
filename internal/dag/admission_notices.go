package dag

import (
	"context"
	"log/slog"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type admissionNoticeKey struct{}
type admissionNotices struct {
	mu     sync.Mutex
	closed bool
	rows   []func()
}

func beginAdmissionNotices(ctx context.Context) (context.Context, *admissionNotices) {
	batch := &admissionNotices{}
	return context.WithValue(ctx, admissionNoticeKey{}, batch), batch
}

func queueAdmissionNotice(ctx context.Context, notice func()) {
	queueAdmissionNotices(ctx, []func(){notice})
}

func queueAdmissionNotices(ctx context.Context, notices []func()) {
	batch, _ := ctx.Value(admissionNoticeKey{}).(*admissionNotices)
	if batch == nil {
		flushRunNotices(&notices)
		return
	}
	batch.mu.Lock()
	if batch.closed {
		batch.mu.Unlock()
		flushRunNotices(&notices)
		return
	}
	batch.rows = append(batch.rows, notices...)
	batch.mu.Unlock()
}

// releaseAdmission releases the owner before any observer, on all exits.
func releaseAdmission(release func(), batch *admissionNotices) {
	prior := recover()
	if prior != nil {
		defer func() { panic(prior) }()
	}
	release()
	batch.mu.Lock()
	batch.closed = true
	rows := batch.rows
	batch.rows = nil
	batch.mu.Unlock()
	flushRunNotices(&rows)
}

// Offering also invokes external code; its notices must leave the owner first.
func (s *Store) releaseOffering(batch *admissionNotices, use **deletionGuardUse) {
	prior := recover()
	if prior != nil {
		defer func() { panic(prior) }()
	}
	s.offering.Unlock()
	// Release the original wrapper after the effect gate, before a callback can
	// synchronously request shutdown and wait for this offer to drain.
	if use != nil && *use != nil {
		(*use).finish()
	}
	batch.mu.Lock()
	batch.closed = true
	rows := batch.rows
	batch.rows = nil
	batch.mu.Unlock()
	flushRunNotices(&rows)
}

// Reconcile's prepared diagnostics run after its registry mutation returns.
func finishStandaloneNotices(batch *admissionNotices) {
	prior := recover()
	if prior != nil {
		defer func() { panic(prior) }()
	}
	batch.mu.Lock()
	batch.closed = true
	rows := batch.rows
	batch.rows = nil
	batch.mu.Unlock()
	flushRunNotices(&rows)
}

type retainedReviewRulingKey struct{}

func useExactAdmissionRun(ctx context.Context, id seam.OpaqueID) bool {
	retained, _ := ctx.Value(retainedReviewRulingKey{}).(seam.OpaqueID)
	return queuedExecutionFrom(ctx) != nil || retained != "" && retained == id
}

func (s *Store) admissionRead(ctx context.Context, id seam.OpaqueID, fn func(*runDoc) error) (err error) {
	if useExactAdmissionRun(ctx, id) {
		run, _, err := s.exactRun(id)
		if err != nil {
			return err
		}
		return fn(run)
	}
	var notices []func()
	defer func() {
		prior := recover()
		if prior != nil {
			defer func() { panic(prior) }()
		}
		queueAdmissionNotices(ctx, notices)
	}()
	return s.readWithNotices(id, fn, &notices)
}

func (s *Store) admissionMutate(ctx context.Context, id seam.OpaqueID, fn func(*runDoc) error) (err error) {
	var notices []func()
	defer func() {
		prior := recover()
		if prior != nil {
			defer func() { panic(prior) }()
		}
		queueAdmissionNotices(ctx, notices)
	}()
	return s.mutateRun(id, useExactAdmissionRun(ctx, id), fn, &notices)
}

func (s *Store) admissionCopyRun(ctx context.Context, id seam.OpaqueID) (*runDoc, error) {
	var copy *runDoc
	err := s.admissionRead(ctx, id, func(run *runDoc) error { var err error; copy, err = cloneRun(run); return err })
	return copy, err
}

// The wrapped handler evaluates the original logger only after admission is
// released. The operation's arguments are the same values supplied by callers.
type admissionLogHandler struct {
	ctx        context.Context
	target     slog.Handler
	transforms []func(slog.Handler) slog.Handler
}

func (h admissionLogHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h admissionLogHandler) Handle(ctx context.Context, record slog.Record) error {
	record = record.Clone()
	queueAdmissionNotice(h.ctx, func() {
		target := h.target
		for _, transform := range h.transforms {
			target = transform(target)
		}
		if target.Enabled(ctx, record.Level) {
			_ = target.Handle(ctx, record)
		}
	})
	return nil
}
func (h admissionLogHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	copyAttrs := append([]slog.Attr(nil), attrs...)
	h.transforms = append(append([]func(slog.Handler) slog.Handler(nil), h.transforms...), func(target slog.Handler) slog.Handler { return target.WithAttrs(copyAttrs) })
	return h
}
func (h admissionLogHandler) WithGroup(name string) slog.Handler {
	h.transforms = append(append([]func(slog.Handler) slog.Handler(nil), h.transforms...), func(target slog.Handler) slog.Handler { return target.WithGroup(name) })
	return h
}
func (s *Store) admissionLogger(ctx context.Context) *slog.Logger {
	if batch, _ := ctx.Value(admissionNoticeKey{}).(*admissionNotices); batch != nil {
		return slog.New(admissionLogHandler{ctx: ctx, target: s.log.Handler()})
	}
	return s.log
}
