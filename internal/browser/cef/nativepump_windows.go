//go:build windows

package cef

// CEF's delayed-work deadline is not permission to stop servicing this
// thread's HWND queue. Drain native work independently before each host
// select; the external pump caps idle waits at 33 ms. Actual
// scheduling and dispatch durations are observed, not promised by that timer.

import (
	"fmt"
	"log/slog"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	nativeUser32            = windows.NewLazySystemDLL("user32.dll")
	nativePeek              = nativeUser32.NewProc("PeekMessageW")
	nativeTranslate         = nativeUser32.NewProc("TranslateMessage")
	nativeDispatch          = nativeUser32.NewProc("DispatchMessageW")
	nativePostThreadMessage = nativeUser32.NewProc("PostThreadMessageW")
)

const (
	nativeRemove        = 1
	nativeWakeMessage   = 0x8000 + 0x4CE
	nativeQuit          = 0x0012
	nativeBatchLimit    = 128
	nativeBatchBudget   = 4 * time.Millisecond
	nativeSlowThreshold = 250 * time.Millisecond
)

// Exact MSG layout, including the reserved final DWORD on Win32/Win64.
type nativeMessage struct {
	hwnd           uintptr
	message        uint32
	wparam, lparam uintptr
	timestamp      uint32
	point          struct{ x, y int32 }
	private        uint32
}

type nativeOperation struct {
	id      uint64
	stage   string
	hwnd    uintptr
	message uint32
	started time.Time
	warned  atomic.Bool
	nested  nativeNested
}

type nativePump struct {
	log                        *slog.Logger
	threadID                   uint32
	active                     atomic.Pointer[nativeOperation]
	stop                       chan struct{}
	done                       chan struct{}
	sequence                   uint64 // host thread only
	dequeued, batches, limited uint64
	elapsed, longest           time.Duration
}

func newNativePump(log *slog.Logger, threadID uint32) *nativePump {
	p := &nativePump{log: log, threadID: threadID, stop: make(chan struct{}), done: make(chan struct{})}
	ownerNativePump.Store(p)
	go p.watch()
	return p
}

// nativeWakeThread posts a private thread message so CEF scheduling notices
// also enter the owner thread message queue. The Go wake channel remains the
// immediate host-loop wake; draining consumes this token before CEF work.
func nativeWakeThread(threadID uint32) {
	if threadID != 0 {
		nativePostThreadMessage.Call(uintptr(threadID), nativeWakeMessage, 0, 0)
	}
}

// drain must run only on the locked CEF thread. Both count and elapsed
// bounds leave room for command admission. A single native callback cannot
// be preempted; the watchdog reports that distinct failure while it occurs.
func (p *nativePump) drain() {
	start := time.Now()
	count := 0
	for count < nativeBatchLimit && time.Since(start) < nativeBatchBudget {
		var msg nativeMessage
		// PeekMessage can itself dispatch synchronous sent messages. Watch
		// it too, otherwise a deadlock before a queued message is returned
		// would be missing from the dispatch-only instrumentation.
		p.begin("peek", 0, 0)
		found, _, _ := nativePeek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, nativeRemove)
		p.end()
		if found == 0 {
			break
		}
		count++
		if msg.message == nativeQuit {
			// Shutdown owns close-before-shutdown ordering. Exiting here
			// would strand live CEF objects and impersonate clean completion.
			p.log.Error("cef.native.unexpected_quit", "module", moduleBrowser,
				"receipt", true, "thread_id", p.threadID, "exit_code", msg.wparam,
				"action", "continue_until_owner_shutdown")
			continue
		}
		trace := traceWindowsInput(&msg) // input-route receipt: OS dequeue
		p.begin("translate_dispatch", msg.hwnd, msg.message)
		nativeTranslate.Call(uintptr(unsafe.Pointer(&msg)))
		nativeDispatch.Call(uintptr(unsafe.Pointer(&msg)))
		p.end()
		if trace != 0 {
			inputTrace.handed(time.Now(), trace) // Chromium's window procedure returned
		}
	}
	duration := time.Since(start)
	p.dequeued += uint64(count)
	p.batches++
	p.elapsed += duration
	if duration > p.longest {
		p.longest = duration
	}
	if count == nativeBatchLimit || duration >= nativeBatchBudget {
		p.limited++
	}
}

func (p *nativePump) begin(stage string, hwnd uintptr, message uint32) {
	p.sequence++
	p.active.Store(&nativeOperation{id: p.sequence, stage: stage, hwnd: hwnd,
		message: message, started: time.Now()})
}

// end judges the longest unserviced gap, not the call's length: a modal
// loop that kept servicing CEF is a long call, not a stall.
func (p *nativePump) end() {
	op := p.active.Swap(nil)
	if op == nil {
		return
	}
	gap := max(op.nested.worst, op.unserviced(time.Now()))
	switch {
	case gap < nativeSlowThreshold:
		if time.Since(op.started) >= nativeSlowThreshold {
			p.logServicedReturn(op, gap)
		}
	case op.warned.CompareAndSwap(false, true):
		p.logSlow("cef.native.slow_return", op, gap)
	case !op.nested.recovered:
		op.nested.recovered = true
		p.logRecovered(op, gap, "call_returned")
	}
}

// Only one warning per blocked operation. No window calls occur here:
// this goroutine observes the owner thread without joining its wait chain.
func (p *nativePump) watch() {
	defer close(p.done)
	ticker := time.NewTicker(nativeSlowThreshold)
	defer ticker.Stop()
	defer ownerNativePump.CompareAndSwap(p, nil)
	for {
		select {
		case <-p.stop:
			return
		case <-ticker.C:
			op := p.active.Load()
			if op == nil {
				continue
			}
			if gap := op.unserviced(time.Now()); gap >= nativeSlowThreshold && op.warned.CompareAndSwap(false, true) {
				p.logSlow("cef.native.stalled", op, gap)
			}
		}
	}
}

func (p *nativePump) stopAndJoin() { close(p.stop); <-p.done }

func (p *nativePump) operationFields(op *nativeOperation) []any {
	return []any{"module", moduleBrowser, "thread_id", p.threadID,
		"operation_id", op.id, "stage", op.stage,
		"hwnd", fmt.Sprintf("0x%X", op.hwnd), "message", fmt.Sprintf("0x%X", op.message),
		"elapsed_ms", time.Since(op.started).Milliseconds()}
}

func (p *nativePump) logCadence() {
	p.log.Debug("cef.native.cadence", "module", moduleBrowser, "thread_id", p.threadID,
		"dequeued_per_5s", p.dequeued, "batches_per_5s", p.batches,
		"limited_batches", p.limited, "service_ms", p.elapsed.Milliseconds(),
		"longest_batch_ms", p.longest.Milliseconds())
	p.dequeued, p.batches, p.limited = 0, 0, 0
	p.elapsed, p.longest = 0, 0
}
