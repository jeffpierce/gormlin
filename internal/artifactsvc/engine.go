package artifactsvc

import (
	"container/list"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"runtime/debug"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/artifactpreview/pdfsheet"
)

// Preview engine limits. excelize, xls and pdfium calls are synchronous and
// cannot be cancelled mid-parse, so a deadline overrun leaves a goroutine
// running. The slot is handed back at the deadline so other previews proceed,
// but only maxOverrun such goroutines may exist at once per engine; past that,
// new previews for that engine fail fast with ERR-PREVIEW-ENGINE-WEDGED
// instead of piling up.
const (
	engineSlots      = 2
	maxOverrun       = 2
	runDeadline      = 25 * time.Second
	queueWait        = 30 * time.Second
	cacheMaxBytes    = 48 << 20
	cacheMaxEntries  = 512
	cacheMaxEntry    = 16 << 20
	failureTTLFile   = 5 * time.Minute
	failureTTLDeadln = 60 * time.Second
)

// result is what a preview computation yields: the payload and an estimate of
// its size in bytes for the cache.
type result struct {
	payload *payload
	size    int
}

type flight struct {
	done chan struct{}
	res  result
	err  error
}

type cached struct {
	key  string
	res  result
	size int
}

type failed struct {
	err     error
	expires time.Time
}

type engine struct {
	log   *slog.Logger
	slots chan struct{}
	// overrun counts abandoned-but-still-running goroutines per engine, so a
	// wedged spreadsheet parser cannot take PDF or document previews down with it.
	overrunMu sync.Mutex
	overruns  map[string]*atomic.Int32
	// deadline and queueWait are fields so tests can shorten them. startupWait
	// is how long a PDF preview waits on the renderer's startup, kept out of
	// deadline; the startup itself runs under its own guard in pdfsheet.
	deadline, queueWait, startupWait time.Duration

	mu      sync.Mutex
	lru     *list.List
	entries map[string]*list.Element
	bytes   int
	flights map[string]*flight
	failed  map[string]failed

	outages outageTracker
}

func newEngine(log *slog.Logger) *engine {
	return &engine{
		log: log, slots: make(chan struct{}, engineSlots), lru: list.New(), deadline: runDeadline, queueWait: queueWait, startupWait: pdfsheet.PDFStartupWait,
		overruns: map[string]*atomic.Int32{}, entries: map[string]*list.Element{}, flights: map[string]*flight{}, failed: map[string]failed{},
		outages: outageTracker{log: log, state: map[string]*outage{}},
	}
}

// do returns the preview for key, computing it with fn at most once however
// many callers ask at the same time. engineName labels logs and outages.
// Callers wait on their own context only: one caller giving up never cancels
// the computation another is waiting for.
func (e *engine) do(ctx context.Context, key, engineName string, fn func(context.Context) (result, error)) (res result, fromCache bool, err error) {
	started := time.Now()
	e.mu.Lock()
	if el, ok := e.entries[key]; ok {
		e.lru.MoveToFront(el)
		hit := el.Value.(*cached).res
		e.mu.Unlock()
		e.log.Debug("artifact preview cache hit", "module", "artifacts", "engine", engineName, "key", key[:12], "elapsed_ms", time.Since(started).Milliseconds())
		return hit, true, nil
	}
	if f, ok := e.failed[key]; ok {
		if time.Now().Before(f.expires) {
			e.mu.Unlock()
			e.log.Debug("artifact preview known failure", "module", "artifacts", "engine", engineName, "key", key[:12], "cause", f.err.Error())
			return result{}, false, f.err
		}
		delete(e.failed, key)
	}
	fl, joined := e.flights[key]
	if !joined {
		fl = &flight{done: make(chan struct{})}
		e.flights[key] = fl
		go e.run(key, engineName, fl, fn)
	}
	e.mu.Unlock()
	select {
	case <-fl.done:
	case <-ctx.Done():
		e.log.Debug("artifact preview caller gone", "module", "artifacts", "engine", engineName, "key", key[:12], "coalesced", joined, "elapsed_ms", time.Since(started).Milliseconds())
		return result{}, false, newPreviewError(CodeCancelled, "The preview request was cancelled.", ctx.Err())
	}
	e.log.Debug("artifact preview cache miss", "module", "artifacts", "engine", engineName, "key", key[:12],
		"coalesced", joined, "ok", fl.err == nil, "elapsed_ms", time.Since(started).Milliseconds())
	return fl.res, false, fl.err
}

// run is the one goroutine per key: it waits for a slot, executes fn under the
// deadline, records the outcome and wakes every waiter.
func (e *engine) run(key, engineName string, fl *flight, fn func(context.Context) (result, error)) {
	res, err := e.execute(key, engineName, fn)
	e.mu.Lock()
	delete(e.flights, key)
	if err == nil {
		e.storeLocked(key, res)
	} else if ttl := failureTTL(err); ttl > 0 {
		e.failed[key] = failed{err: err, expires: time.Now().Add(ttl)}
		if len(e.failed) > 256 {
			e.pruneFailedLocked()
		}
	}
	fl.res, fl.err = res, err
	e.mu.Unlock()
	// The outage record is updated before any waiter wakes, so a caller that
	// returns from do sees its outcome counted (and its WARN or recovery
	// logged); closing first let a test count logs before note ran (CI run
	// 46845880429, and 2/200 locally on 61309bc1d).
	e.outages.note(engineName, err)
	close(fl.done)
}

func (e *engine) execute(key, engineName string, fn func(context.Context) (result, error)) (result, error) {
	queued := time.Now()
	wait := time.NewTimer(e.queueWait)
	defer wait.Stop()
	select {
	case e.slots <- struct{}{}:
	case <-wait.C:
		return result{}, newPreviewError(CodeBusy, "Previews are busy; try again in a moment.", fmt.Errorf("no preview slot free after %s", e.queueWait))
	}
	overrun := e.overrunFor(engineName)
	if n := overrun.Load(); n >= maxOverrun {
		<-e.slots
		return result{}, newPreviewError(CodeWedged, "The preview engine is stuck on earlier files; try again later.",
			fmt.Errorf("%d overrun %s goroutines still running", n, engineName))
	}
	e.log.Debug("artifact preview start", "module", "artifacts", "engine", engineName, "key", key[:12],
		"queue_wait_ms", time.Since(queued).Milliseconds(), "overrun", overrun.Load())
	ctx, cancel := context.WithTimeout(context.Background(), e.deadline)
	defer cancel()
	type outcome struct {
		res result
		err error
	}
	done := make(chan outcome, 1)
	var released atomic.Bool
	release := func() {
		if released.CompareAndSwap(false, true) {
			<-e.slots
		}
	}
	go func() {
		defer func() {
			if p := recover(); p != nil {
				e.log.Error("artifact preview engine panic", "module", "artifacts", "engine", engineName,
					"key", key[:12], "panic", fmt.Sprint(p), "stack", string(debug.Stack()))
				done <- outcome{err: newPreviewError(CodePanic, "The preview engine crashed on this file.", fmt.Errorf("panic: %v", p))}
			}
		}()
		r, err := fn(ctx)
		done <- outcome{r, err}
	}()
	select {
	case o := <-done:
		release()
		return o.res, o.err
	case <-ctx.Done():
		// The engine call cannot be interrupted. Give the slot back, count the
		// goroutine as overrun until it really returns, and fail typed.
		n := overrun.Add(1)
		release()
		go func() {
			<-done
			overrun.Add(-1)
			e.log.Debug("artifact preview overrun goroutine finished", "module", "artifacts", "engine", engineName, "key", key[:12])
		}()
		e.log.Debug("artifact preview deadline overrun", "module", "artifacts", "engine", engineName, "key", key[:12],
			"deadline_ms", e.deadline.Milliseconds(), "overrun_in_flight", n)
		return result{}, newPreviewError(CodeDeadline, "The preview took too long and was abandoned.", fmt.Errorf("%s exceeded %s", engineName, e.deadline))
	}
}

func (e *engine) overrunFor(engineName string) *atomic.Int32 {
	e.overrunMu.Lock()
	defer e.overrunMu.Unlock()
	c := e.overruns[engineName]
	if c == nil {
		c = new(atomic.Int32)
		e.overruns[engineName] = c
	}
	return c
}

func (e *engine) storeLocked(key string, res result) {
	if res.size > cacheMaxEntry || res.payload == nil {
		return
	}
	if el, ok := e.entries[key]; ok {
		e.bytes -= el.Value.(*cached).size
		e.lru.Remove(el)
	}
	e.entries[key] = e.lru.PushFront(&cached{key: key, res: res, size: res.size})
	e.bytes += res.size
	for e.bytes > cacheMaxBytes || e.lru.Len() > cacheMaxEntries {
		last := e.lru.Back()
		old := last.Value.(*cached)
		e.lru.Remove(last)
		delete(e.entries, old.key)
		e.bytes -= old.size
	}
}

func (e *engine) pruneFailedLocked() {
	now := time.Now()
	for k, f := range e.failed {
		if now.After(f.expires) {
			delete(e.failed, k)
		}
	}
}

// failureTTL says how long a failure may be answered from memory. Failures
// caused by the file are stable; a deadline overrun is remembered briefly so a
// retry button cannot relaunch the same stuck parse. Busy, wedged, cancelled
// and engine-startup failures are never cached. PDF renderer startup runs
// before the deadline starts (previewPDF), so a deadline overrun is never a
// startup that was still running.
func failureTTL(err error) time.Duration {
	var pe *PreviewError
	if !errors.As(err, &pe) {
		return 0
	}
	switch {
	case pe.Code == CodeDeadline:
		return failureTTLDeadln
	case pe.fileCaused():
		return failureTTLFile
	}
	return 0
}
