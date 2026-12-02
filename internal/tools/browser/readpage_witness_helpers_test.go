package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/tools"
)

// lockedLog is the JSON slog sink for the witness: every line the family,
// readsnap and dom write, so the witness can count INFO lines per call and
// prove no page text was logged.
type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

func (l *lockedLog) mark() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Len()
}

type logLine struct {
	Level string `json:"level"`
	Msg   string `json:"msg"`
	raw   map[string]any
}

func (l *lockedLog) since(mark int) []logLine {
	l.mu.Lock()
	text := l.buf.String()[mark:]
	l.mu.Unlock()
	var out []logLine
	for _, row := range strings.Split(text, "\n") {
		if strings.TrimSpace(row) == "" {
			continue
		}
		var line logLine
		if json.Unmarshal([]byte(row), &line) == nil {
			_ = json.Unmarshal([]byte(row), &line.raw)
			out = append(out, line)
		}
	}
	return out
}

func (l *lockedLog) all() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

// levels summarises a call's log lines as "INFO:msg; WARN:msg" (DEBUG counted only).
func levels(lines []logLine) (string, int) {
	var parts []string
	debug := 0
	for _, line := range lines {
		if line.Level == "DEBUG" {
			debug++
			continue
		}
		parts = append(parts, line.Level+":"+line.Msg)
	}
	return strings.Join(parts, "; "), debug
}

func findLog(lines []logLine, msg string) map[string]any {
	for _, line := range lines {
		if line.Msg == msg {
			return line.raw
		}
	}
	return nil
}

// fakeClock drives the store's TTL without waiting ten minutes.
type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

// tickingClock follows real time plus any advance.
func (c *fakeClock) tick() {
	go func() {
		for range time.Tick(10 * time.Millisecond) {
			c.advance(10 * time.Millisecond)
		}
	}()
}

type witnessCall struct {
	payload map[string]any
	err     error
	lines   []logLine
	ms      int64
}

// dispatch runs one real Family.Dispatch call and decodes the framed JSON.
func dispatch(t *testing.T, logs *lockedLog, f *Family, args map[string]any) witnessCall {
	t.Helper()
	raw, _ := json.Marshal(args)
	mark, started := logs.mark(), time.Now()
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "op-witness"})
	result, err := f.Dispatch(ctx, tools.ToolCall{ID: "call-witness", Arguments: raw})
	call := witnessCall{err: err, ms: time.Since(started).Milliseconds()}
	call.lines = logs.since(mark)
	if err != nil {
		return call
	}
	if len(result.Blocks) != 1 {
		t.Fatalf("result has %d blocks", len(result.Blocks))
	}
	if err := json.Unmarshal(result.Blocks[0].Data, &call.payload); err != nil {
		t.Fatalf("decode result: %v", err)
	}
	return call
}

func (c witnessCall) str(key string) string {
	value, _ := c.payload[key].(string)
	return value
}

func (c witnessCall) num(key string) int {
	value, _ := c.payload[key].(float64)
	return int(value)
}

func (c witnessCall) items(key string) []any {
	value, _ := c.payload[key].([]any)
	return value
}

// pageAll follows cursorKey from first until absent, returning every page in
// the order served.
func pageAll(t *testing.T, logs *lockedLog, f *Family, base map[string]any, first witnessCall, cursorKey string) []witnessCall {
	t.Helper()
	pages := []witnessCall{first}
	for current := first; current.str(cursorKey) != ""; {
		args := map[string]any{}
		for k, v := range base {
			args[k] = v
		}
		args["cursor"] = current.str(cursorKey)
		current = dispatch(t, logs, f, args)
		if current.err != nil {
			t.Fatalf("page %d: %v", len(pages), current.err)
		}
		pages = append(pages, current)
		if len(pages) > 5000 {
			t.Fatal("paging did not end")
		}
	}
	return pages
}

// contiguous checks each page starts where the previous one ended (forward
// order) and returns the joined text.
func contiguous(pages []witnessCall) (string, bool) {
	var joined strings.Builder
	ok, at := true, pages[0].num("position")
	for _, page := range pages {
		if page.num("position") != at {
			ok = false
		}
		at = page.num("end")
		joined.WriteString(page.str("content"))
	}
	return joined.String(), ok
}

func reversed(pages []witnessCall) []witnessCall {
	out := make([]witnessCall, len(pages))
	for i := range pages {
		out[len(pages)-1-i] = pages[i]
	}
	return out
}
