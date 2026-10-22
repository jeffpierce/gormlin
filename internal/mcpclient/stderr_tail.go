package mcpclient

import (
	"errors"
	"regexp"
	"strings"
	"sync"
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

// stderrTail is a thread-safe byte tail. Redaction happens when exposed so
// partial writes cannot bypass a pattern boundary.
type stderrTail struct {
	mu sync.Mutex
	b  []byte
}

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if len(t.b) > maxStderrTail {
		t.b = append(t.b[:0], t.b[len(t.b)-maxStderrTail:]...)
	}
	return len(p), nil
}

func (t *stderrTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	value := strings.ToValidUTF8(string(t.b), "[invalid-utf8]")
	for _, pattern := range credentialPatterns {
		value = pattern.ReplaceAllString(value, "$1[REDACTED]")
	}
	if len(value) > maxStderrTail {
		value = value[len(value)-maxStderrTail:]
	}
	return strings.TrimSpace(strings.ToValidUTF8(value, "[invalid-utf8]"))
}
