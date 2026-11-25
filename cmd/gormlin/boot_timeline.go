package main

import (
	"log/slog"
	"sync"
	"time"
)

// bootTimeline names where startup time goes. main() stamps it first; every
// stage after that records the monotonic time since then. The log writer does
// not exist for the first stages, so their stamps are held and written, with
// their true elapsed times, the moment a logger is attached.
//
// A gap between two stamps with nothing inside it is real unnamed time, which
// is the point: the next measurement shows which stage to split.
type bootTimeline struct {
	mu      sync.Mutex
	start   time.Time // monotonic reading taken at the top of main()
	last    time.Time
	log     *slog.Logger
	pending []bootStamp
}

type bootStamp struct {
	stage      string
	sinceStart time.Duration
	took       time.Duration
}

var bootClock bootTimeline

// markProcessStart is the first statement of main().
func markProcessStart() {
	now := time.Now()
	bootClock.mu.Lock()
	bootClock.start, bootClock.last = now, now
	bootClock.mu.Unlock()
}

// sinceProcessStart is the elapsed time since main() began; zero before that.
func (t *bootTimeline) sinceProcessStart() time.Duration {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.start.IsZero() {
		return 0
	}
	return time.Since(t.start)
}

// mark records that stage just finished. stage_ms is the time since the
// previous stamp; elapsed_ms_since_process_start is the running total.
func (t *bootTimeline) mark(stage string) {
	t.mu.Lock()
	if t.start.IsZero() {
		t.mu.Unlock()
		return
	}
	now := time.Now()
	stamp := bootStamp{stage: stage, sinceStart: now.Sub(t.start), took: now.Sub(t.last)}
	t.last = now
	log := t.log
	if log == nil {
		t.pending = append(t.pending, stamp)
	}
	t.mu.Unlock()
	if log != nil {
		emitBootStamp(log, stamp)
	}
}

// attach gives the timeline its logger and writes every held stamp. The first
// line also carries how long the process existed before main() ran (runtime
// init, DLL loading, CEF gate), when the OS can say.
func (t *bootTimeline) attach(log *slog.Logger) {
	t.mu.Lock()
	t.log = log
	held := t.pending
	t.pending = nil
	start := t.start
	t.mu.Unlock()
	if start.IsZero() {
		return
	}
	attrs := []any{"module", "cli", "receipt", true, "stage", "process-start", "held_stages", len(held)}
	if created, ok := processCreationTime(); ok {
		attrs = append(attrs, "process_created_at", created.UTC().Format(time.RFC3339Nano),
			"pre_main_ms", start.Sub(created).Milliseconds())
	}
	log.Info("boot stage timing", attrs...)
	for _, stamp := range held {
		emitBootStamp(log, stamp)
	}
}

func emitBootStamp(log *slog.Logger, s bootStamp) {
	log.Info("boot stage timing", "module", "cli", "receipt", true, "stage", s.stage,
		"stage_ms", s.took.Milliseconds(), "elapsed_ms_since_process_start", s.sinceStart.Milliseconds())
	if runtimeMilestones[s.stage] {
		writeRuntimeReceipt(log, s.stage) // heap, GC and CPU at this boot milestone (runtime_receipt.go)
	}
}
