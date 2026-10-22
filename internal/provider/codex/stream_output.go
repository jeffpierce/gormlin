package codex

import (
	"strings"
	"time"
	"unicode/utf8"
)

const (
	outputTailBytes    = 2048
	outputTailLines    = 12
	outputNoteInterval = 300 * time.Millisecond
)

// outputTail keeps the last few lines of a running native command so its card
// shows live output instead of a constant "still running". The completed
// item still carries Codex's full aggregated output.
type outputTail struct {
	buf      string
	total    int
	lastNote time.Time
}

func (t *outputTail) append(delta string) {
	t.total += len(delta)
	t.buf += delta
	if len(t.buf) > outputTailBytes {
		cut := len(t.buf) - outputTailBytes
		for cut < len(t.buf) && !utf8.RuneStart(t.buf[cut]) {
			cut++
		}
		t.buf = t.buf[cut:]
	}
}

// note returns the progress text to show, or "" when the card was refreshed
// too recently. Throttling bounds frame volume for chatty commands.
func (t *outputTail) note(now time.Time) string {
	if !t.lastNote.IsZero() && now.Sub(t.lastNote) < outputNoteInterval {
		return ""
	}
	t.lastNote = now
	text := strings.ReplaceAll(t.buf, "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > outputTailLines {
		lines = lines[len(lines)-outputTailLines:]
	}
	body := strings.Join(lines, "\n")
	if strings.TrimSpace(body) == "" {
		return "Running; no output yet."
	}
	if t.total > len(t.buf) {
		return "…\n" + body
	}
	return body
}

// progressNote picks the live card text for one native progress notification.
func (s *turnSignals) progressNote(itemID, kind, message, delta string, now time.Time) string {
	if kind != itemTypeCommandExecution {
		if message = providerSentence(message); message != "" {
			return message
		}
		return "Provider tool is still running."
	}
	tail := s.output[itemID]
	if tail == nil {
		tail = &outputTail{}
		s.output[itemID] = tail
	}
	tail.append(delta)
	return tail.note(now)
}
