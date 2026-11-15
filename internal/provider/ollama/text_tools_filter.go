package ollama

import (
	"encoding/json"
	"strings"
	"unicode"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const textToolResultOpen = "<tool_result"

// textToolFilter separates calls from streamed assistant text under the text
// tool protocol. Tagged text is released as soon as it cannot begin a call
// tag (at most len(textToolOpen)-1 bytes late); a call body is held until its
// close tag, and text after a call is held until the answer ends or another
// call starts. An answer that opens with JSON or a code fence is held whole:
// small models often write a bare or fenced call (witnessed with gemma3:1b on
// Ollama 0.40.4: "```json {...} ```", "```tool_call {...} ```"), which counts
// as a call only when it names one of the offered tools and nothing but the
// closing fence (or a tool result the model invented, which is dropped)
// follows it: JSON followed by prose is an example the model is showing, not
// a call, and is never run. A tagged call must name an offered
// tool too. A <tool_result> the model writes itself after a call is
// fabricated and is dropped.
type textToolFilter struct {
	names      map[string]bool
	lead       string
	leadDone   bool
	bare       bool
	bareText   strings.Builder
	hold       string
	inCall     bool
	body       strings.Builder
	afterCall  bool
	tail       strings.Builder
	calls      int
	malformed  int
	fabricated int
	// prose counts answers that opened with a call-shaped JSON naming an
	// offered tool and then went on in prose; unknown counts tagged calls
	// naming a tool that was not offered. Neither is run.
	prose   int
	unknown int
}

func newTextToolFilter(definitions []seam.ToolDefinition) *textToolFilter {
	f := &textToolFilter{names: make(map[string]bool, len(definitions))}
	for _, d := range definitions {
		f.names[d.Name] = true
	}
	return f
}

type textToolPart struct {
	text string
	call bool
}

// push returns text and call bodies in their original stream order.
func (f *textToolFilter) push(s string) []textToolPart {
	if !f.leadDone {
		f.lead += s
		trimmed := strings.TrimLeftFunc(f.lead, unicode.IsSpace)
		if trimmed == "" {
			return nil
		}
		f.leadDone, s, f.lead = true, f.lead, ""
		f.bare = trimmed[0] == '{' || trimmed[0] == '[' || trimmed[0] == '`'
	}
	if f.bare {
		f.bareText.WriteString(s)
		if textToolTagOutsideString(f.bareText.String(), textToolOpen) < 0 {
			return nil
		}
		// An explicit tag inside switches to the tagged protocol.
		f.bare, s = false, f.bareText.String()
		f.bareText.Reset()
	}
	return f.pushTagged(s)
}

func (f *textToolFilter) pushTagged(s string) []textToolPart {
	var parts []textToolPart
	text := func(s string) {
		if s != "" {
			parts = append(parts, textToolPart{text: s})
		}
	}
	t := f.hold + s
	f.hold = ""
	for t != "" {
		switch {
		case f.inCall:
			buffered := f.body.String() + t
			end := textToolTagOutsideString(buffered, textToolClose)
			if end < 0 {
				f.body.Reset()
				f.body.WriteString(buffered)
				return parts
			}
			parts = append(parts, textToolPart{text: buffered[:end], call: true})
			f.body.Reset()
			f.inCall, f.afterCall, t = false, true, buffered[end+len(textToolClose):]
		case f.afterCall:
			f.tail.WriteString(t)
			held := f.tail.String()
			start := strings.Index(held, textToolOpen)
			if start < 0 {
				return parts
			}
			text(f.afterCallText(held[:start]))
			f.tail.Reset()
			f.afterCall, f.inCall, t = false, true, held[start+len(textToolOpen):]
		default:
			if start := strings.Index(t, textToolOpen); start >= 0 {
				text(beforeFence(t[:start]))
				f.inCall, t = true, t[start+len(textToolOpen):]
				continue
			}
			keep := 0
			for k := min(len(textToolOpen)-1, len(t)); k > 0; k-- {
				if strings.HasSuffix(t, textToolOpen[:k]) {
					keep = k
					break
				}
			}
			text(t[:len(t)-keep])
			f.hold, t = t[len(t)-keep:], ""
		}
	}
	return parts
}

// finish releases what is held when the answer ends. A tagged call the model
// left without its close tag still counts when its body is a complete call.
func (f *textToolFilter) finish() []textToolPart {
	switch {
	case !f.leadDone:
		visible := f.lead
		f.lead = ""
		return []textToolPart{{text: visible}}
	case f.bare:
		raw := f.bareText.String()
		f.bareText.Reset()
		f.bare = false
		if bodies, rest := f.bareCalls(raw); len(bodies) > 0 {
			parts := make([]textToolPart, 0, len(bodies)+1)
			for _, body := range bodies {
				parts = append(parts, textToolPart{text: body, call: true})
			}
			return append(parts, textToolPart{text: f.afterCallText(rest)})
		}
		return []textToolPart{{text: raw}}
	case f.afterCall:
		visible := f.afterCallText(f.tail.String())
		f.tail.Reset()
		f.afterCall = false
		return []textToolPart{{text: visible}}
	}
	visible := f.hold
	f.hold = ""
	if !f.inCall {
		return []textToolPart{{text: visible}}
	}
	body := f.body.String()
	f.body.Reset()
	f.inCall = false
	if _, _, ok := parseTextToolCall(body); ok {
		return []textToolPart{{text: visible}, {text: body, call: true}}
	}
	return []textToolPart{{text: visible + textToolOpen + body}}
}

// afterCallText is the prose a model wrote after a call: a fence it wrapped
// around the call is not prose, and a tool result it wrote itself is dropped.
func (f *textToolFilter) afterCallText(text string) string {
	if at := strings.Index(text, textToolResultOpen); at >= 0 {
		f.fabricated++
		text = text[:at]
	}
	text = strings.TrimPrefix(strings.TrimLeftFunc(text, unicode.IsSpace), "```")
	return strings.TrimSpace(beforeFence(text))
}

// beforeFence drops a code-fence opener ("```" or "```json") at the end of a
// segment, keeping any prose before it.
func beforeFence(segment string) string {
	trimmed := strings.TrimRightFunc(segment, unicode.IsSpace)
	at := strings.LastIndex(trimmed, "```")
	if at < 0 || strings.IndexFunc(trimmed[at+3:], func(r rune) bool { return !unicode.IsLetter(r) && r != '_' }) >= 0 {
		return segment
	}
	return trimmed[:at]
}

// bareCalls reads an answer that is only a call (or a list of calls), bare or
// in a code fence, possibly with a stray close tag. Every call must name an
// offered tool, and nothing but whitespace, the closing fence and an invented
// tool result may follow; otherwise none is a call and the answer is prose.
func (f *textToolFilter) bareCalls(raw string) ([]string, string) {
	text := strings.TrimSpace(raw)
	fenced := strings.HasPrefix(text, "```")
	if fenced {
		text = text[3:]
		if newline := strings.IndexByte(text, '\n'); newline >= 0 && !strings.ContainsAny(text[:newline], "{[") {
			text = text[newline+1:]
		}
	}
	decoder := json.NewDecoder(strings.NewReader(text))
	var first json.RawMessage
	if decoder.Decode(&first) != nil {
		return nil, ""
	}
	rest := text[decoder.InputOffset():]
	candidates := []json.RawMessage{first}
	if len(first) > 0 && first[0] == '[' && json.Unmarshal(first, &candidates) != nil {
		return nil, ""
	}
	bodies := make([]string, 0, len(candidates))
	for _, candidate := range candidates {
		name, _, ok := parseTextToolCall(string(candidate))
		if !ok || !f.names[name] {
			return nil, ""
		}
		bodies = append(bodies, string(candidate))
	}
	trailing := strings.TrimSpace(rest)
	for strings.HasPrefix(trailing, textToolClose) {
		trailing = strings.TrimSpace(strings.TrimPrefix(trailing, textToolClose))
	}
	if fenced {
		trailing = strings.TrimSpace(strings.TrimPrefix(trailing, "```"))
	}
	switch {
	case trailing == "":
		return bodies, ""
	case strings.HasPrefix(trailing, textToolResultOpen):
		// A result the model invented for its own call: the call stands and
		// afterCallText drops the invention.
		return bodies, trailing
	}
	f.prose++
	return nil, ""
}
