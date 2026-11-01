//go:build darwin

package cef

import (
	"log/slog"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
)

// mainStallThreshold matches starvationThreshold and Windows'
// nativeSlowThreshold: a main-thread stage this long is a visible freeze.
const mainStallThreshold = 250 * time.Millisecond

// The macOS main thread runs everything RunMainThread selects. Each stage is
// one candidate cause of a pump stall: a queued main task, a host command (a
// shim call made for some Go caller), CEF's own work (shim_do_work, where a
// native <select> popup's nested menu loop runs), or the AppKit event pump
// (menu bar tracking, window drags).
const (
	mainStageTask    = "main_task"
	mainStageCommand = "host_command"
	mainStageCEFWork = "cef_work"
	mainStageAppKit  = "appkit_events"
)

type mainThreadOperation struct {
	id           uint64
	stage        string
	dispatchID   uint64
	content      bool
	fn           func() error
	queuedAt     time.Time
	started      time.Time
	menuSessions int
	warned       atomic.Bool
}

type mainThreadStall struct {
	stage      string
	elapsed    time.Duration
	dispatchID uint64
	fn         func() error
	menu       bool
}

// mainThreadWatch names the stage that held the main thread. Like Windows'
// nativePump watchdog it observes from its own goroutine and never joins the
// main thread's wait chain; one WARN per blocked operation, then one line when
// it returns. begin/end/takeLongest run only on the main thread.
type mainThreadWatch struct {
	active       atomic.Pointer[mainThreadOperation]
	menuDepth    func() int
	menuSessions func() int
	sequence     uint64
	longest      mainThreadStall
}

func newMainThreadWatch(menuDepth, menuSessions func() int) *mainThreadWatch {
	if menuDepth == nil {
		menuDepth = func() int { return 0 }
	}
	if menuSessions == nil {
		menuSessions = func() int { return 0 }
	}
	return &mainThreadWatch{menuDepth: menuDepth, menuSessions: menuSessions}
}

func (w *mainThreadWatch) begin(stage string, request *doRequest) {
	if w == nil {
		return
	}
	w.sequence++
	op := &mainThreadOperation{id: w.sequence, stage: stage, started: time.Now(), menuSessions: w.menuSessions()}
	if request != nil {
		op.dispatchID, op.content, op.fn, op.queuedAt = request.id, request.contentCommand, request.fn, request.queuedAt
	}
	w.active.Store(op)
}

func (w *mainThreadWatch) end() {
	if w == nil {
		return
	}
	op := w.active.Swap(nil)
	if op == nil {
		return
	}
	elapsed := time.Since(op.started)
	menu := w.menuSessions() != op.menuSessions
	if elapsed > w.longest.elapsed {
		w.longest = mainThreadStall{stage: op.stage, elapsed: elapsed, dispatchID: op.dispatchID, fn: op.fn, menu: menu}
	}
	if elapsed < mainStallThreshold {
		return
	}
	attrs := mainThreadFields(op, elapsed, "menu_tracked", menu)
	if op.warned.CompareAndSwap(false, true) {
		slog.Default().Warn("cef.mainthread.slow_return", attrs...)
	} else {
		slog.Default().Info("cef.mainthread.recovered", attrs...)
	}
}

func (w *mainThreadWatch) run(stop <-chan struct{}) {
	ticker := time.NewTicker(mainStallThreshold)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			op := w.active.Load()
			if op == nil {
				continue
			}
			elapsed := time.Since(op.started)
			if elapsed >= mainStallThreshold && op.warned.CompareAndSwap(false, true) {
				slog.Default().Warn("cef.mainthread.stalled",
					mainThreadFields(op, elapsed, "menu_tracking", w.menuDepth() > 0)...)
			}
		}
	}
}

// takeLongest reports the longest stage since the previous CEF work call and
// starts a new interval. pump.fire calls it, so a starvation line names what
// held the thread instead of only how late the work ran.
func (w *mainThreadWatch) takeLongest() []any {
	if w == nil {
		return nil
	}
	stall := w.longest
	w.longest = mainThreadStall{}
	if stall.elapsed < mainStallThreshold/2 {
		return []any{"stall_stage", "none_observed", "longest_stage_ms", stall.elapsed.Milliseconds(),
			"stall_note", "no single main-thread stage ran long; the pump loop itself was delayed"}
	}
	attrs := []any{"stall_stage", stall.stage, "stall_stage_ms", stall.elapsed.Milliseconds(), "menu_tracked", stall.menu}
	if stall.stage == mainStageCommand {
		attrs = append(attrs, "stall_dispatch_id", stall.dispatchID, "stall_command", mainCommandName(stall.fn))
	}
	return attrs
}

func (w *mainThreadWatch) resetInterval() {
	if w != nil {
		w.longest = mainThreadStall{}
	}
}

func mainThreadFields(op *mainThreadOperation, elapsed time.Duration, extra ...any) []any {
	attrs := []any{"module", moduleBrowser, "receipt", true, "operation_id", op.id,
		"stage", op.stage, "elapsed_ms", elapsed.Milliseconds()}
	if op.stage == mainStageCommand {
		attrs = append(attrs, "dispatch_id", op.dispatchID, "content_command", op.content,
			"queue_wait_ms", op.started.Sub(op.queuedAt).Milliseconds(), "command", mainCommandName(op.fn))
	}
	return append(attrs, extra...)
}

// mainCommandName is the Go closure a host command ran, e.g.
// "cef.(*Host).observedRendererRead.func1". Built only when logged.
func mainCommandName(fn func() error) string {
	if fn == nil {
		return ""
	}
	f := runtime.FuncForPC(reflect.ValueOf(fn).Pointer())
	if f == nil {
		return "unavailable"
	}
	name := f.Name()
	if slash := strings.LastIndex(name, "/"); slash >= 0 {
		name = name[slash+1:]
	}
	return name
}
