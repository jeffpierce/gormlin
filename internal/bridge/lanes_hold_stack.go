package bridge

import (
	"bytes"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

// holdWatch notes where a drainer job is once it has held its lane long
// enough to be reported (laneHoldReceipt): the goroutine's state (the lock or
// channel it is blocked on) and the innermost Gormlin functions on its stack.
// The hold receipt names it, so a slow handler that reported nothing is still
// explained by the log. The timer fires only because the hold has lasted that
// long; it repeats nothing.
type holdWatch struct {
	timer *time.Timer
	where atomic.Pointer[string]
}

func watchHold() *holdWatch {
	w := &holdWatch{}
	id := currentGoroutineID()
	if id == "" {
		return w
	}
	w.timer = time.AfterFunc(laneHoldReceipt, func() {
		if where := goroutineWhere(id); where != "" {
			w.where.Store(&where)
		}
	})
	return w
}

func (w *holdWatch) stop() {
	if w != nil && w.timer != nil {
		w.timer.Stop()
	}
}

func (w *holdWatch) at() string {
	if w == nil {
		return ""
	}
	if p := w.where.Load(); p != nil {
		return *p
	}
	return ""
}

func currentGoroutineID() string {
	buf := make([]byte, 64)
	buf = buf[:runtime.Stack(buf, false)]
	fields := bytes.Fields(buf)
	if len(fields) < 2 || string(fields[0]) != "goroutine" {
		return ""
	}
	if _, err := strconv.ParseUint(string(fields[1]), 10, 64); err != nil {
		return ""
	}
	return string(fields[1])
}

// goroutineWhere is "[state] innermost <- caller <- ..." for goroutine id:
// function names only, never arguments or values.
func goroutineWhere(id string) string {
	buf := make([]byte, 1<<20)
	all := string(buf[:runtime.Stack(buf, true)])
	header := "goroutine " + id + " ["
	start := strings.Index(all, header)
	if start < 0 {
		return ""
	}
	block := all[start:]
	if end := strings.Index(block, "\n\n"); end >= 0 {
		block = block[:end]
	}
	lines := strings.Split(block, "\n")
	state := strings.TrimSuffix(strings.TrimPrefix(lines[0], header), "]:")
	var frames []string
	for _, line := range lines[1:] {
		if line == "" || strings.HasPrefix(line, "\t") {
			continue
		}
		name := line
		if i := strings.LastIndex(name, "("); i > 0 && strings.HasSuffix(name, ")") {
			name = name[:i]
		}
		if !strings.Contains(name, "/gormlin/") && !strings.HasPrefix(name, "sync.") {
			continue
		}
		name = name[strings.LastIndex(name, "/")+1:]
		if strings.HasPrefix(name, "bridge.") && len(frames) > 0 {
			break // the lane's own frames follow the handler's
		}
		frames = append(frames, name)
		if len(frames) == 6 {
			break
		}
	}
	return "[" + state + "] " + strings.Join(frames, " <- ")
}
