//go:build windows || darwin || linux

package cef

// input_trace_log.go -- the log goroutine for input_trace.go: per-event
// DEBUG receipts, the stuck-input watchdog (WARN), and the per-interval INFO
// aggregate. Owner-thread callers only enqueue; every line is written here.

import (
	"context"
	"fmt"
	"log/slog"
	"runtime"
	"time"
)

type inputNoteKind uint8

const (
	noteReceipt     inputNoteKind = iota + 1 // DEBUG cef.input.receipt
	noteLateDequeue                          // WARN cef.input.stuck stage=os_queue
	noteRecovered                            // INFO cef.input.stuck_recovered
)

type inputNote struct {
	kind               inputNoteKind
	rec                inputRecord
	workStart, workEnd time.Time
	count              int // noteRecovered: warned records completed by this run
}

// ensureStarted starts the log goroutine once; trigger names the first
// caller (host_start, cef_schedule or native_input) in the started receipt.
func (t *inputTracer) ensureStarted(trigger string) { t.start.Do(func() { go t.run(trigger) }) }

// run lives for the process: it holds no CEF state and ticks four times a
// second, so it can see an owner thread that has stopped turning.
func (t *inputTracer) run(trigger string) {
	// A receipt, so it survives an unselected browser module: when this line
	// is missing, the tracer never started and no interval line can follow.
	log := hostLog(getActiveHost())
	log.Info("cef.input.trace started", "module", moduleBrowser, "receipt", true,
		"platform", runtime.GOOS, "trigger", trigger, "host_active", getActiveHost() != nil,
		"interval_ms", inputIntervalEvery.Milliseconds(), "stuck_after_ms", inputStuckAfter.Milliseconds(),
		"debug_receipts", inputTraceDebugEnabled(log))
	ticker := time.NewTicker(inputWatchTick)
	defer ticker.Stop()
	intervalStart := time.Now()
	for {
		select {
		case n := <-t.notes:
			if h := getActiveHost(); h != nil {
				t.logNote(h, n)
			}
		case now := <-ticker.C:
			h := getActiveHost()
			if h == nil {
				t.mu.Lock()
				clear(t.pending)
				t.pending = t.pending[:0]
				t.mu.Unlock()
				continue
			}
			t.debug.Store(inputTraceDebugEnabled(hostLog(h)))
			t.checkStuck(h, now)
			if elapsed := now.Sub(intervalStart); elapsed >= inputIntervalEvery {
				t.logInterval(hostLog(h), elapsed)
				intervalStart = now
			}
		}
	}
}

// checkStuck names the oldest input that reached a stage and then waited
// past inputStuckAfter with no CEF work run. One WARN per bound interval;
// the rest are counted in the interval line.
func (t *inputTracer) checkStuck(h *Host, now time.Time) {
	t.mu.Lock()
	var oldest *inputRecord
	var oldestSince time.Time
	n := 0
	for _, rec := range t.pending {
		since := t.stuckSince(rec)
		if rec.warned || now.Sub(since) < inputStuckAfter {
			continue
		}
		rec.warned = true
		n++
		if oldest == nil || since.Before(oldestSince) {
			oldest, oldestSince = rec, since
		}
	}
	if n == 0 {
		t.mu.Unlock()
		return
	}
	t.st.stuck += int64(n)
	if !t.lastWarn.IsZero() && now.Sub(t.lastWarn) < inputStuckAfter {
		t.st.suppressed += int64(n)
		t.mu.Unlock()
		return
	}
	t.lastWarn = now
	rec, stage := *oldest, t.stageOf(oldest)
	running, sinceWork := time.Duration(-1), time.Duration(-1)
	if t.workDepth > 0 {
		running = now.Sub(t.workStarted)
	}
	if !t.lastWorkEnd.IsZero() {
		sinceWork = now.Sub(t.lastWorkEnd)
	}
	pending := len(t.pending)
	t.mu.Unlock()
	attrs := append(rec.attrs(), "stage", stage, "stuck_ms", inputMS(now.Sub(oldestSince)),
		"os_queue_ms", inputMS(rec.osQueue), "stuck_inputs", n, "pending_inputs", pending,
		"cef_work_running_ms", inputMS(running), "since_last_cef_work_ms", inputMS(sinceWork))
	if !rec.handed.IsZero() {
		attrs = append(attrs, "dispatch_ms", inputMS(rec.handed.Sub(rec.dequeued)))
	}
	t.logStuck(h, attrs)
}

// logStuck writes the stuck line: WARN, except during startup and teardown,
// where the pump starvation tracker already treats owner-thread lag as an
// expected INFO receipt.
func (t *inputTracer) logStuck(h *Host, attrs []any) {
	log := hostLog(h)
	attrs = append(attrs, "bound_ms", inputStuckAfter.Milliseconds())
	if h.pump != nil {
		if cause := h.pump.starve.teardown.Load(); cause != nil {
			log.Info("cef.input.stuck", append(attrs, "receipt", true, "phase", "teardown", "teardown_cause", *cause)...)
			return
		}
	}
	if time.Since(starvationBoot) < starvationStartupGrace {
		log.Info("cef.input.stuck", append(attrs, "receipt", true, "phase", "startup")...)
		return
	}
	log.Warn("cef.input.stuck", append(attrs,
		"cause", inputStuckCause(attrs),
		"effect", "page_does_not_react_to_this_input_until_cef_work_runs")...)
}

// inputStuckCause names, per stage, what the owner thread failed to do.
func inputStuckCause(attrs []any) string {
	stage := ""
	for i := 0; i+1 < len(attrs); i += 2 {
		if attrs[i] == "stage" {
			stage, _ = attrs[i+1].(string)
		}
	}
	switch stage {
	case "os_queue":
		return "owner_loop_did_not_dequeue_the_input_in_time"
	case "os_dispatch":
		return "native_dispatch_did_not_return_and_no_cef_work_ran_during_it"
	case "awaiting_cef_work":
		return "no_cef_work_run_began_after_the_handoff"
	case "cef_work_running":
		// Also true while a context menu or other nested loop runs inside CEF.
		return "cef_work_run_after_the_handoff_has_not_returned"
	}
	return "unknown_stage"
}

func (t *inputTracer) logNote(h *Host, n inputNote) {
	log := hostLog(h)
	rec := n.rec
	switch n.kind {
	case noteReceipt:
		log.Debug("cef.input.receipt", append(rec.attrs(),
			"os_queue_ms", inputMS(rec.osQueue),
			"dispatch_ms", inputMS(rec.handed.Sub(rec.dequeued)),
			"await_work_ms", inputMS(max(n.workStart.Sub(rec.handed), 0)),
			"work_ms", inputMS(n.workEnd.Sub(n.workStart)),
			"total_ms", inputMS(n.workEnd.Sub(rec.dequeued)+max(rec.osQueue, 0)))...)
	case noteRecovered:
		log.Info("cef.input.stuck_recovered", append(rec.attrs(), "receipt", true,
			"recovered_inputs", n.count,
			"total_ms", inputMS(n.workEnd.Sub(rec.dequeued)+max(rec.osQueue, 0)))...)
	case noteLateDequeue:
		t.mu.Lock()
		now := time.Now()
		if !t.lastWarn.IsZero() && now.Sub(t.lastWarn) < inputStuckAfter {
			t.st.suppressed++
			t.mu.Unlock()
			return
		}
		t.lastWarn = now
		t.mu.Unlock()
		t.logStuck(h, append(rec.attrs(), "stage", "os_queue", "detected", "at_dequeue",
			"stuck_ms", inputMS(rec.osQueue), "os_queue_ms", inputMS(rec.osQueue)))
	}
}

// logInterval writes one INFO aggregate when the interval saw input or CEF
// scheduling, then resets the interval counters.
func (t *inputTracer) logInterval(log *slog.Logger, elapsed time.Duration) {
	calls, now, idle := t.schedCalls.Swap(0), t.schedNow.Swap(0), t.schedIdle.Swap(0)
	t.mu.Lock()
	st := t.st
	t.st = inputStats{}
	pending := len(t.pending)
	t.mu.Unlock()
	var inputs int64
	for _, n := range st.inputs {
		inputs += n
	}
	if calls == 0 && inputs == 0 && st.stuck == 0 {
		log.Debug("cef.pump.interval_quiet", "module", moduleBrowser, "platform", runtime.GOOS,
			"interval_ms", elapsed.Milliseconds(), "cef_work_runs", st.workRuns, "pending_inputs", pending)
		return
	}
	// receipt=true: the diag handler drops an INFO record of an unselected
	// module unless it is a receipt, and this summary must appear without
	// --debug=browser (gormlin_bugs:151).
	log.Info("cef.pump.interval", "module", moduleBrowser, "receipt", true, "platform", runtime.GOOS,
		"interval_ms", elapsed.Milliseconds(),
		"schedule_calls", calls, "schedule_now", now, "schedule_idle", idle,
		"cef_work_runs", st.workRuns, "cef_work_ms", inputMS(st.workTotal),
		"cef_work_max_ms", inputMS(st.workMax), "cef_work_gap_max_ms", inputMS(st.workGapMax),
		"inputs", inputs, "mouse_down", st.inputs[inputMouseDown], "mouse_up", st.inputs[inputMouseUp],
		"key_down", st.inputs[inputKeyDown], "key_up", st.inputs[inputKeyUp], "wheel", st.inputs[inputWheel],
		"inputs_completed", st.completed, "input_total_max_ms", inputMS(st.maxTotal),
		"os_queue_max_ms", inputMS(st.maxOSQueue), "dispatch_max_ms", inputMS(st.maxDispatch),
		"await_work_max_ms", inputMS(st.maxAwait), "stuck_inputs", st.stuck,
		"stuck_warnings_suppressed", st.suppressed, "untracked_inputs", st.overflow,
		"receipts_dropped", st.drops, "pending_inputs", pending)
}

func (rec *inputRecord) attrs() []any {
	role := "unknown"
	if int(rec.target.role) < len(inputRoleNames) {
		role = inputRoleNames[rec.target.role]
	}
	return []any{"module", moduleBrowser, "correlation_id", rec.id, "kind", inputKindNames[rec.kind],
		"platform", runtime.GOOS, "target_role", role, "handle", rec.target.handle,
		"native_window", fmt.Sprintf("0x%X", rec.target.native)}
}

// inputMS reports a duration in milliseconds at microsecond resolution; -1
// means not measured.
func inputMS(d time.Duration) float64 {
	if d < 0 {
		return -1
	}
	return float64(d.Microseconds()) / 1000
}

func hostLog(h *Host) *slog.Logger {
	if h != nil && h.log != nil {
		return h.log
	}
	return slog.Default()
}

func inputTraceDebugEnabled(log *slog.Logger) bool {
	if filter, ok := log.Handler().(interface {
		ModuleEnabled(string, slog.Level) bool
	}); ok {
		return filter.ModuleEnabled(moduleBrowser, slog.LevelDebug)
	}
	return log.Enabled(context.Background(), slog.LevelDebug)
}
