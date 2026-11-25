package diag

import (
	"context"
	"log/slog"
	"sync"
)

// The early logger (stderr and the ring) exists before the log file can open: profile prep, the config seed and
// the single-instance claim log on it, and a GUI launch has no stderr, so a WARN there reached no file. EarlyBuffer
// is one more sink on the early handler: it keeps each record the early handler admits, up to a bound, until
// ReplayInto writes them to the file sink with their original time and AttrEarly=true. From then on it writes each
// new record straight to that sink, so a logger kept from early boot (the single-instance holder's) keeps reaching
// the file. Records were already judged by the early handler's level, so the replay does not judge them again.

// DefaultEarlyBufferLimit bounds the records kept before the log file opens.
const DefaultEarlyBufferLimit = 1024

// AttrEarly marks a record written to the file when it opened, not when it was logged.
const AttrEarly = "logged_before_log_file"

// EarlyReplay is what one ReplayInto wrote.
type EarlyReplay struct {
	Written, Dropped, Failed int
}

// EarlyBuffer keeps early records until the file sink exists. Its zero value is not usable; use NewEarlyBuffer.
type EarlyBuffer struct {
	mu      sync.Mutex
	limit   int
	records []earlyRecord
	dropped int
	target  slog.Handler // set once by ReplayInto
}

// earlyStep is one WithAttrs (attrs) or WithGroup (group) applied to the early logger.
type earlyStep struct {
	group string
	attrs []slog.Attr
}

type earlyRecord struct {
	ctx   context.Context
	steps []earlyStep
	r     slog.Record
}

// NewEarlyBuffer returns a buffer that keeps at most limit records (DefaultEarlyBufferLimit when limit <= 0).
func NewEarlyBuffer(limit int) *EarlyBuffer {
	if limit <= 0 {
		limit = DefaultEarlyBufferLimit
	}
	return &EarlyBuffer{limit: limit}
}

// Handler is the sink to add to the early handler.
func (b *EarlyBuffer) Handler() slog.Handler { return &earlySink{buf: b} }

// ReplayInto writes the kept records to target, in the order they were logged, and sends every later record
// straight there. A second call writes nothing and keeps the first target.
func (b *EarlyBuffer) ReplayInto(target slog.Handler) EarlyReplay {
	b.mu.Lock()
	defer b.mu.Unlock() // held through the replay so a record logged meanwhile cannot land before older ones
	if b.target != nil || target == nil {
		return EarlyReplay{}
	}
	records, out := b.records, EarlyReplay{Dropped: b.dropped}
	b.records, b.dropped, b.target = nil, 0, target
	for _, kept := range records {
		kept.r.AddAttrs(slog.Bool(AttrEarly, true))
		if err := derive(target, kept.steps).Handle(kept.ctx, kept.r); err != nil {
			out.Failed++
			continue
		}
		out.Written++
	}
	return out
}

type earlySink struct {
	buf   *EarlyBuffer
	steps []earlyStep
}

func (*earlySink) Enabled(context.Context, slog.Level) bool { return true }

func (s *earlySink) Handle(ctx context.Context, r slog.Record) error {
	b := s.buf
	b.mu.Lock()
	if target := b.target; target != nil {
		b.mu.Unlock()
		return derive(target, s.steps).Handle(ctx, r)
	}
	defer b.mu.Unlock()
	if len(b.records) >= b.limit {
		b.dropped++
		return nil
	}
	b.records = append(b.records, earlyRecord{ctx: context.WithoutCancel(ctx), steps: s.steps, r: r.Clone()})
	return nil
}

func (s *earlySink) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return s
	}
	return &earlySink{buf: s.buf, steps: appendStep(s.steps, earlyStep{attrs: append([]slog.Attr(nil), attrs...)})}
}

func (s *earlySink) WithGroup(name string) slog.Handler {
	if name == "" {
		return s
	}
	return &earlySink{buf: s.buf, steps: appendStep(s.steps, earlyStep{group: name})}
}

func appendStep(steps []earlyStep, step earlyStep) []earlyStep {
	return append(append(make([]earlyStep, 0, len(steps)+1), steps...), step)
}

func derive(h slog.Handler, steps []earlyStep) slog.Handler {
	for _, step := range steps {
		if step.group != "" {
			h = h.WithGroup(step.group)
		} else {
			h = h.WithAttrs(step.attrs)
		}
	}
	return h
}
