package appserver

import (
	"bufio"
	"errors"
	"io"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
	"unicode/utf8"
)

const stderrTailLines, stderrTailLineBytes = 32, 1024

var stderrSecrets = regexp.MustCompile(`(?i)\bsk-[a-z0-9_-]+|\beyJ[a-z0-9_-]+(?:\.[a-z0-9_-]+){0,2}|\bBearer\s+[^\s"']+|"(?:access_token|refresh_token|id_token|api_key|account_id)"\s*:\s*"[^"\r\n]*"`)

// The ring is private. Operative transport diagnostics prohibit stderr bodies;
// startup receipts expose only fixed causes, numeric errors and tail counts.
type stderrTail struct {
	mu    sync.Mutex
	lines [stderrTailLines]string
	next  int
	count int
}

func (t *stderrTail) add(line string) {
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	line = stderrSecrets.ReplaceAllString(line, "[redacted]")
	if len(line) > stderrTailLineBytes {
		line = line[:stderrTailLineBytes]
		for !utf8.ValidString(line) {
			line = line[:len(line)-1]
		}
	}
	t.mu.Lock()
	t.lines[t.next] = line
	t.next = (t.next + 1) % stderrTailLines
	if t.count < stderrTailLines {
		t.count++
	}
	t.mu.Unlock()
}

func (t *stderrTail) snapshot() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	lines := make([]string, t.count)
	start := (t.next - t.count + stderrTailLines) % stderrTailLines
	for i := range lines {
		lines[i] = t.lines[(start+i)%stderrTailLines]
	}
	return lines
}

func (c *Conn) startStderr(r io.Reader) {
	c.stderrDone = make(chan struct{})
	go func() {
		defer close(c.stderrDone)
		c.drainStderr(r)
	}()
}

func (c *Conn) drainStderr(r io.Reader) {
	rd := bufio.NewReaderSize(r, 8*1024)
	line := make([]byte, 0, 8*1024)
	const maxCapturedLineBytes = 64 * 1024
	for {
		part, err := rd.ReadSlice('\n')
		if remaining := maxCapturedLineBytes - len(line); remaining > 0 {
			if len(part) > remaining {
				part = part[:remaining]
			}
			line = append(line, part...)
		}
		if errors.Is(err, bufio.ErrBufferFull) {
			continue // Discard the overflow while continuing to drain the pipe.
		}
		observedAt := time.Now()
		text := string(line)
		c.stderrTail.add(text)
		c.observeStderrRetry(text, observedAt)
		line = line[:0]
		if err != nil {
			if !errors.Is(err, io.EOF) {
				var errno syscall.Errno
				_ = errors.As(err, &errno)
				slog.Warn("codex app-server stderr read failed", "module", "provider.codex", "cause_type", "stderr_read_failed", "errno", int(errno), "effect", "startup diagnostics may lack the child stderr tail")
			}
			return
		}
	}
}

func (c *Conn) logStartupFailure(phase string, err error) {
	waitStderrDrain(c.stderrDone)
	lines := c.stderrTail.snapshot()
	bytes := 0
	for _, line := range lines {
		bytes += len(line)
	}
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	var rpc rpcError
	_ = errors.As(err, &rpc)
	slog.Error("codex app-server startup failed", "module", "provider.codex.process_tree", "pid", c.PID(),
		"phase", phase, "cause_type", processTreeCause(err), "errno", int(errno), "rpc_code", rpc.Code,
		"stderr_tail_lines", len(lines), "stderr_tail_bytes", bytes)
}

func waitStderrDrain(done <-chan struct{}) {
	if done != nil {
		select {
		case <-done:
		case <-time.After(100 * time.Millisecond):
		}
	}
}
