package artifactsvc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

type record struct {
	level slog.Level
	msg   string
	attrs map[string]any
}

type sink struct {
	mu   sync.Mutex
	recs []record
}

func (s *sink) Enabled(context.Context, slog.Level) bool { return true }
func (s *sink) WithAttrs([]slog.Attr) slog.Handler       { return s }
func (s *sink) WithGroup(string) slog.Handler            { return s }
func (s *sink) Handle(_ context.Context, r slog.Record) error {
	rec := record{level: r.Level, msg: r.Message, attrs: map[string]any{}}
	r.Attrs(func(a slog.Attr) bool { rec.attrs[a.Key] = a.Value.Any(); return true })
	s.mu.Lock()
	s.recs = append(s.recs, rec)
	s.mu.Unlock()
	return nil
}
func (s *sink) count(level slog.Level, msg string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, r := range s.recs {
		if r.level == level && strings.HasPrefix(r.msg, msg) {
			n++
		}
	}
	return n
}

func testEngine(t *testing.T) (*engine, *sink) {
	t.Helper()
	s := &sink{}
	e := newEngine(slog.New(s))
	e.deadline, e.queueWait = 150*time.Millisecond, 400*time.Millisecond
	return e, s
}

func key(n string) string { return n + strings.Repeat("0", 64-len(n)) }

func ok(text string) result { return result{payload: &payload{Text: text}, size: len(text)} }

// Ten identical concurrent requests run the computation once, and a later
// request is answered from the content-addressed cache without running it.
func TestIdenticalRequestsCoalesceAndCache(t *testing.T) {
	e, logs := testEngine(t)
	var runs atomic.Int32
	gate := make(chan struct{})
	fn := func(context.Context) (result, error) {
		runs.Add(1)
		<-gate
		return ok("rendered"), nil
	}
	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, _, err := e.do(context.Background(), key("a"), "pdf", fn)
			if err != nil || res.payload.Text != "rendered" {
				t.Errorf("waiter got %v, %v", res, err)
			}
		}()
	}
	time.Sleep(50 * time.Millisecond)
	close(gate)
	wg.Wait()
	if n := runs.Load(); n != 1 {
		t.Fatalf("computation ran %d times for 10 coalesced requests", n)
	}
	_, hit, err := e.do(context.Background(), key("a"), "pdf", fn)
	if err != nil || !hit || runs.Load() != 1 {
		t.Fatalf("second request: hit=%v err=%v runs=%d", hit, err, runs.Load())
	}
	if logs.count(slog.LevelDebug, "artifact preview cache hit") != 1 || logs.count(slog.LevelDebug, "artifact preview cache miss") == 0 {
		t.Fatalf("cache hit/miss must be logged at DEBUG: %+v", logs.recs)
	}
}

// A waiter that gives up never cancels the computation another waiter needs.
func TestCallerCancelDoesNotPoisonOthers(t *testing.T) {
	e, _ := testEngine(t)
	gate := make(chan struct{})
	fn := func(context.Context) (result, error) { <-gate; return ok("done"), nil }
	gone, cancel := context.WithCancel(context.Background())
	first := make(chan error, 1)
	go func() { _, _, err := e.do(gone, key("b"), "pdf", fn); first <- err }()
	time.Sleep(30 * time.Millisecond)
	second := make(chan result, 1)
	go func() { r, _, _ := e.do(context.Background(), key("b"), "pdf", fn); second <- r }()
	time.Sleep(30 * time.Millisecond)
	cancel()
	if err := <-first; asPreviewError(err).Code != CodeCancelled {
		t.Fatalf("cancelled caller err = %v", err)
	}
	close(gate)
	if r := <-second; r.payload == nil || r.payload.Text != "done" {
		t.Fatalf("second waiter lost its result: %+v", r)
	}
}

// excelize/xls/pdfium cannot be cancelled mid-parse. A deadline overrun is a
// typed failure, the slot is handed back, other previews keep working, and no
// more than maxOverrun stuck goroutines can exist: past that, new previews fail
// fast instead of piling up.
func TestDeadlineOverrunIsTypedAndOverrunGoroutinesAreCapped(t *testing.T) {
	e, logs := testEngine(t)
	stuck := make(chan struct{})
	hang := func(context.Context) (result, error) { <-stuck; return ok("late"), nil }
	for i := 0; i < maxOverrun; i++ {
		_, _, err := e.do(context.Background(), key(fmt.Sprint("c", i)), "spreadsheet", hang)
		if pe := asPreviewError(err); pe.Code != CodeDeadline {
			t.Fatalf("hung parse %d: %v", i, err)
		}
	}
	if n := e.overrunFor("spreadsheet").Load(); n != maxOverrun {
		t.Fatalf("overrun in flight = %d, want %d", n, maxOverrun)
	}
	// Both slots were handed back, and the wedge is per engine, so a PDF preview still runs.
	res, _, err := e.do(context.Background(), key("d"), "pdf", func(context.Context) (result, error) { return ok("fine"), nil })
	if err != nil || res.payload.Text != "fine" {
		t.Fatalf("unrelated preview blocked by overrun goroutines: %v", err)
	}
	// The cap: a third stuck parse is refused up front, typed, without a goroutine.
	started := time.Now()
	_, _, err = e.do(context.Background(), key("e"), "spreadsheet", hang)
	if pe := asPreviewError(err); pe.Code != CodeWedged || time.Since(started) > 100*time.Millisecond {
		t.Fatalf("over the overrun cap: %v after %s", err, time.Since(started))
	}
	// The same stuck file is answered from the failure cache, not re-run.
	var reruns atomic.Int32
	_, _, err = e.do(context.Background(), key("c0"), "spreadsheet", func(context.Context) (result, error) { reruns.Add(1); return ok("x"), nil })
	if asPreviewError(err).Code != CodeDeadline || reruns.Load() != 0 {
		t.Fatalf("known-stuck file re-ran: %v runs=%d", err, reruns.Load())
	}
	close(stuck)
	deadline := time.Now().Add(2 * time.Second)
	for e.overrunFor("spreadsheet").Load() != 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if n := e.overrunFor("spreadsheet").Load(); n != 0 {
		t.Fatalf("overrun goroutines never drained: %d", n)
	}
	if logs.count(slog.LevelDebug, "artifact preview deadline overrun") != maxOverrun {
		t.Fatalf("overrun not logged: %+v", logs.recs)
	}
}

func TestPanicInEngineIsTypedNotACrash(t *testing.T) {
	e, logs := testEngine(t)
	_, _, err := e.do(context.Background(), key("f"), "pdf", func(context.Context) (result, error) { panic("boom") })
	if pe := asPreviewError(err); pe.Code != CodePanic {
		t.Fatalf("panic surfaced as %v", err)
	}
	if logs.count(slog.LevelError, "artifact preview engine panic") != 1 {
		t.Fatalf("a panic is a defect and must be logged at ERROR: %+v", logs.recs)
	}
}

// gormlin:284: a failure that clears by itself is not a WARN; the same engine
// failing three times in a row is one WARN, not one per retry, and recovery is
// reported once. A file the engine could not read is the file's fault and
// neither warns nor counts as an outage.
func TestEngineOutageWarnsOncePerOutage(t *testing.T) {
	e, logs := testEngine(t)
	engineDown := func(context.Context) (result, error) {
		return result{}, newPreviewError("ERR-PREVIEW-PDF-ENGINE", "x", errors.New("wasm instance unavailable"))
	}
	for i := 0; i < 2; i++ {
		e.do(context.Background(), key(fmt.Sprint("g", i)), "pdf", engineDown)
	}
	if n := logs.count(slog.LevelWarn, ""); n != 0 {
		t.Fatalf("two failures must not WARN yet, got %d", n)
	}
	for i := 2; i < 6; i++ {
		e.do(context.Background(), key(fmt.Sprint("g", i)), "pdf", engineDown)
	}
	if n := logs.count(slog.LevelWarn, "artifact preview engine failing"); n != 1 {
		t.Fatalf("one outage = one WARN, got %d", n)
	}
	badFile := func(context.Context) (result, error) {
		return result{}, newPreviewError("ERR-PREVIEW-PDF-INVALID", "x", errors.New("not a pdf"))
	}
	e.do(context.Background(), key("h"), "pdf", badFile)
	if n := logs.count(slog.LevelInfo, "artifact preview engine recovered"); n != 1 {
		t.Fatalf("recovery after the outage must be reported once, got %d", n)
	}
	for i := 0; i < 5; i++ {
		e.do(context.Background(), key(fmt.Sprint("i", i)), "pdf", badFile)
	}
	if n := logs.count(slog.LevelWarn, ""); n != 1 {
		t.Fatalf("corrupt files must never warn; total WARN = %d", n)
	}
}
