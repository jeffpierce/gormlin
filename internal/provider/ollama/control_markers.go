package ollama

import "strings"

// Gemma channel control markers occasionally leak into Ollama's thinking field.
// Only a leading open marker (plus one optional newline) and a trailing close
// marker of a reasoning segment are removed; mid-text occurrences are kept and
// only counted by the observations.
const (
	gemmaChannelOpen  = "<|channel>thought"
	gemmaChannelClose = "<channel|>"
)

// stripReplayMarkers removes the leading/trailing markers from stored
// reasoning that is being replayed. The stored transcript is never mutated.
func stripReplayMarkers(s string) (out string, opens, closes int) {
	if strings.HasPrefix(s, gemmaChannelOpen) {
		s = s[len(gemmaChannelOpen):]
		if strings.HasPrefix(s, "\r\n") {
			s = s[2:]
		} else if strings.HasPrefix(s, "\n") {
			s = s[1:]
		}
		opens = 1
	}
	if strings.HasSuffix(s, gemmaChannelClose) {
		s = s[:len(s)-len(gemmaChannelClose)]
		closes = 1
	}
	return s, opens, closes
}

// reasoningFilter strips the markers from a streamed reasoning sequence.
// Decision rule: until the first len(open) bytes (plus the byte(s) that decide
// the optional newline) are known, reasoning is held back; it is released as
// soon as the prefix is ruled out, matched, or the segment ends. After that,
// only a trailing suffix that could still be the start of the close marker is
// held, so reasoning is never delayed by more than len(close)-1 bytes.
type reasoningFilter struct {
	started       bool
	head          string
	hold          string
	opens, closes int
}

func (f *reasoningFilter) push(s string) string {
	if !f.started {
		f.head += s
		rest, ok := f.decideHead(false)
		if !ok {
			return ""
		}
		f.started, f.head, s = true, "", rest
	}
	t := f.hold + s
	keep := 0
	for k := min(len(gemmaChannelClose), len(t)); k > 0; k-- {
		if strings.HasSuffix(t, gemmaChannelClose[:k]) {
			keep = k
			break
		}
	}
	f.hold = t[len(t)-keep:]
	return t[:len(t)-keep]
}

// finish ends the current reasoning segment (content, tool call or done
// arrived) and releases everything held, dropping a trailing close marker.
func (f *reasoningFilter) finish() string {
	var s string
	if !f.started {
		s, _ = f.decideHead(true)
		f.started, f.head = true, ""
	}
	t := f.hold + s
	f.hold = ""
	if strings.HasSuffix(t, gemmaChannelClose) {
		t = t[:len(t)-len(gemmaChannelClose)]
		f.closes++
	}
	return t
}

func (f *reasoningFilter) decideHead(final bool) (string, bool) {
	h := f.head
	if len(h) < len(gemmaChannelOpen) && strings.HasPrefix(gemmaChannelOpen, h) {
		return h, final
	}
	if !strings.HasPrefix(h, gemmaChannelOpen) {
		return h, true
	}
	rest := h[len(gemmaChannelOpen):]
	if !final && (rest == "" || rest == "\r") {
		return "", false
	}
	if strings.HasPrefix(rest, "\r\n") {
		rest = rest[2:]
	} else if strings.HasPrefix(rest, "\n") {
		rest = rest[1:]
	}
	f.opens++
	return rest, true
}

func (f *reasoningFilter) kinds() string {
	var k []string
	if f.opens > 0 {
		k = append(k, "gemma_channel_open")
	}
	if f.closes > 0 {
		k = append(k, "gemma_channel_close")
	}
	return strings.Join(k, ",")
}

func countMarkers(s string) (opens, closes int) {
	return strings.Count(s, "<|channel>"), strings.Count(s, gemmaChannelClose)
}
