package mcpclient

import (
	"bytes"
	"errors"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

type connectionFailure struct{ cause, stderr string }

func (e connectionFailure) Error() string { return e.cause }
func failureDetails(err error) (string, string) {
	var failure connectionFailure
	if errors.As(err, &failure) {
		return failure.cause, failure.stderr
	}
	return safeCause(err), ""
}

const maxStderrTail = 4 << 10

var credentialPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(authorization\s*[:=]\s*)(bearer\s+)?[^\s,;]+`),
	regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/=-]+`),
	regexp.MustCompile(`(?i)(access[_-]?token|api[_-]?key|client[_-]?secret|password)(\s*[:=]\s*)[^\s,;]+`),
	regexp.MustCompile(`(?i)(token|secret)(\s*[:=]\s*)[^\s,;]+`),
	regexp.MustCompile(`(?i)(https?://[^:/\s]+:)[^@/\s]+@`),
	regexp.MustCompile(`(?i)\b(?:sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9]{20,}|xox[baprs]-[A-Za-z0-9-]{10,})\b`),
	regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\b`),
	regexp.MustCompile(`\b[A-Za-z0-9_./+=-]{48,}\b`),
}

// stderrTail is a thread-safe byte tail, exposed redacted. Redaction runs
// BEFORE the tail is cut to size: cutting first can cut a credential's prefix
// off ("api_key=" losing "api_") and leave the value where no pattern matches
// it. So the raw window kept is twice the exposed size, trimmed at a line
// break, and the exposed text is cut only after redaction. When the window
// could not be trimmed at a line break, its first token, which may be the
// tail of a credential whose prefix was dropped, is dropped too.
type stderrTail struct {
	mu sync.Mutex
	b  []byte
	// partial: the window starts mid-line, after bytes that were dropped.
	partial bool
}

const stderrWindow = 2 * maxStderrTail

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > stderrWindow {
		cut := len(t.b) - stderrWindow
		if nl := bytes.IndexByte(t.b[cut:], '\n'); nl >= 0 && nl < maxStderrTail {
			cut, t.partial = cut+nl+1, false
		} else {
			t.partial = true
		}
		t.b = append(t.b[:0], t.b[cut:]...)
	}
	return len(p), nil
}

func (t *stderrTail) String() string {
	t.mu.Lock()
	raw, partial := string(t.b), t.partial
	t.mu.Unlock()
	if partial {
		if i := strings.IndexAny(raw, " \t\r\n"); i >= 0 {
			raw = raw[i:]
		} else {
			raw = ""
		}
	}
	value := redactStderr(strings.ToValidUTF8(raw, "[invalid-utf8]"))
	if len(value) > maxStderrTail {
		cut := len(value) - maxStderrTail
		for cut < len(value) && !utf8.RuneStart(value[cut]) {
			cut++
		}
		value = value[cut:]
	}
	return strings.TrimSpace(value)
}

func redactStderr(value string) string {
	for _, pattern := range credentialPatterns {
		value = pattern.ReplaceAllString(value, "$1[REDACTED]")
	}
	return value
}
