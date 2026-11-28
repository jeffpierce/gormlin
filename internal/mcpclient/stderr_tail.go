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

// stderrTail is a thread-safe tail of a server's stderr, kept redacted.
//
// Raw bytes are never cut before they are redacted: cutting can drop a
// credential's key ("api_key=" losing "api_") and leave its value where no
// pattern matches it. So stderr is redacted as it arrives, a segment at a
// time, and only redacted text is ever cut to size. A segment ends at a line
// break, or, for a line longer than stderrWindow, at its last space, so a
// token is never split. A key whose value is in the next segment
// ("password:" then "hunter2", across a line break or a split) makes the next
// segment's first token redacted too. A run longer than stderrWindow with no
// space at all is dropped whole, with a marker, rather than cut.
//
// Memory is bounded: raw bytes not yet redacted stay under stderrWindow, the
// redacted tail under 2*maxStderrTail, and the run tail under 64 bytes.
type stderrTail struct {
	mu sync.Mutex
	// raw is the segment not yet redacted.
	raw []byte
	// out is the redacted tail.
	out []byte
	// redactFirst: the last segment ended with a credential key, so the next
	// token is its value.
	redactFirst bool
	// skipping: a run with no space is being dropped; runTail is its last
	// bytes, to tell whether it ended with a credential key.
	skipping bool
	runTail  []byte
	// runValue: the run being dropped held a byte that can be a credential's
	// value, not only ":" and "=". A run of separators alone keeps a pending
	// redaction for the value after it.
	runValue bool
}

const stderrWindow = 2 * maxStderrTail

const droppedRunMarker = "[stderr run without a break dropped]"

// danglingKey is a segment ending with a credential key whose value has not
// come yet.
var danglingKey = regexp.MustCompile(`(?i)(?:authorization|bearer|access[_-]?token|api[_-]?key|client[_-]?secret|password|token|secret)\s*[:=]?\s*$`)

// leadingValue is a segment's first token, with the separators before it. A
// separator is never taken as the value itself.
var leadingValue = regexp.MustCompile(`(?i)^([\s:=]*)(?:bearer\s+)?[^\s,;:=][^\s,;]*`)

// noValueYet is a segment holding only what comes between a credential key and
// its value: whitespace, ":" or "=", and the word Bearer. A pending redaction
// carries over it to the segment that holds the value.
var noValueYet = regexp.MustCompile(`(?i)^[\s:=]*(?:bearer[\s:=]*)?$`)

func (t *stderrTail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, b := range p {
		t.writeByte(b)
	}
	return len(p), nil
}

// stderrBreak is a byte that ends a token: the whitespace RE2's \s matches
// ([\t\n\f\r ]), the same set the credential patterns read as a break, so
// the tail never splits where a pattern would read one token, or joins what
// a pattern would read as two.
func stderrBreak(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\f' || b == '\r'
}

func (t *stderrTail) writeByte(b byte) {
	space := stderrBreak(b)
	if t.skipping {
		if !space && b != ',' && b != ';' {
			t.runValue = t.runValue || (b != ':' && b != '=')
			t.runTail = append(t.runTail, b)
			if len(t.runTail) > 64 {
				t.runTail = append(t.runTail[:0], t.runTail[len(t.runTail)-32:]...)
			}
			return
		}
		t.skipping = false
		if !t.redactFirst || t.runValue {
			t.redactFirst = danglingKey.Match(t.runTail)
		}
		t.runTail = t.runTail[:0]
	}
	t.raw = append(t.raw, b)
	if b == '\n' {
		t.commit(len(t.raw))
		return
	}
	if len(t.raw) < stderrWindow {
		return
	}
	if cut := bytes.LastIndexAny(t.raw, " \t\f\r"); cut >= 0 {
		// The break goes with the segment, so even a break at the very start
		// commits something and raw stays within the window.
		t.commit(cut + 1)
		return
	}
	// A whole window with no break: drop it, and the rest of the run.
	t.runTail = append(t.runTail[:0], t.raw[len(t.raw)-32:]...)
	t.runValue = bytes.ContainsFunc(t.raw, func(r rune) bool { return r != ':' && r != '=' })
	t.raw, t.skipping = t.raw[:0], true
	t.appendOut([]byte(droppedRunMarker))
}

// commit redacts raw[:n] and moves it to the redacted tail.
func (t *stderrTail) commit(n int) {
	segment := t.raw[:n]
	t.appendOut([]byte(t.redact(segment)))
	if !t.redactFirst || !noValueYet.Match(segment) {
		t.redactFirst = danglingKey.Match(segment)
	}
	t.raw = append(t.raw[:0], t.raw[n:]...)
}

func (t *stderrTail) redact(segment []byte) string {
	value := strings.ToValidUTF8(string(segment), "[invalid-utf8]")
	if t.redactFirst {
		value = leadingValue.ReplaceAllString(value, "${1}[REDACTED]")
	}
	return redactStderr(value)
}

// appendOut keeps the redacted tail bounded; it cuts only redacted text.
func (t *stderrTail) appendOut(redacted []byte) {
	t.out = append(t.out, redacted...)
	if len(t.out) > 2*maxStderrTail {
		t.out = append(t.out[:0], cutFront(t.out, maxStderrTail)...)
	}
}

// cutFront keeps the last max bytes of redacted text, from a line start when
// one is near, otherwise from a rune start.
func cutFront(text []byte, max int) []byte {
	if len(text) <= max {
		return text
	}
	cut := len(text) - max
	if nl := bytes.IndexByte(text[cut:], '\n'); nl >= 0 && nl < max/4 {
		return text[cut+nl+1:]
	}
	for cut < len(text) && !utf8.RuneStart(text[cut]) {
		cut++
	}
	return text[cut:]
}

func (t *stderrTail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	whole := append(append([]byte(nil), t.out...), t.redact(t.raw)...)
	return strings.TrimSpace(string(cutFront(whole, maxStderrTail)))
}

func redactStderr(value string) string {
	for _, pattern := range credentialPatterns {
		value = pattern.ReplaceAllString(value, "$1[REDACTED]")
	}
	return value
}
