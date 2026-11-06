package contextplan

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

// spanRetainer lifts exact spans out of source text and numbers them after the
// last id already carried, so a placeholder names one excerpt for good.
type spanRetainer struct {
	next int
	out  []RetainedSourceExcerpt
	// The last JSON "text" string seen (keyed by source, part and pointer), so
	// a sibling "data" copy of it is not retained twice.
	textKey, textValue string
}

func retainedPlaceholder(id int) string {
	return fmt.Sprintf("%sR%d%s", placeholderOpen, id, placeholderClose)
}

// text returns the summarizer's view of one source text field: the field with
// each exact span replaced in place by its placeholder. A field that is one
// JSON value declares its structure and is walked instead of lexed.
func (r *spanRetainer) text(text, source, part string) string {
	if view, ok := r.json(text, source, part); ok {
		return view
	}
	spans := exactSpans(text, lexRetainedText(text))
	if len(spans) == 0 {
		return text
	}
	var b strings.Builder
	last := 0
	for _, s := range spans {
		b.WriteString(text[last:s.start])
		b.WriteString(r.keep(source, fmt.Sprintf("%sbytes:%d-%d", part, s.start, s.end), text[s.start:s.end]))
		last = s.end
	}
	b.WriteString(text[last:])
	return b.String()
}

func (r *spanRetainer) keep(source, part, text string) string {
	r.next++
	r.out = append(r.out, RetainedSourceExcerpt{ID: r.next, Source: source, Part: part, Text: text})
	return renderPlaceholder(r.next, text)
}

type textSpan struct{ start, end int }

// exactSpans joins adjacent exact tokens when only whitespace and punctuation
// separate them; a prose word or a blank line ends a span. A list of numbers,
// a run of records, or a value with its unit stays one excerpt.
func exactSpans(text string, toks []token) []textSpan {
	var spans []textSpan
	open := false
	for _, t := range toks {
		switch {
		case t.kind == tokProse:
			open = false
		case open && !hasBlankLine(text[spans[len(spans)-1].end:t.start]):
			spans[len(spans)-1].end = t.end
		default:
			spans = append(spans, textSpan{t.start, t.end})
			open = true
		}
	}
	return spans
}

// hasBlankLine reports a whole line of only whitespace inside the gap.
func hasBlankLine(gap string) bool {
	lines := strings.Split(gap, "\n")
	for i := 1; i < len(lines)-1; i++ {
		if strings.TrimSpace(lines[i]) == "" {
			return true
		}
	}
	return false
}

// json walks a text that is one JSON object or array. Keys, true, false and
// null stay visible; each number is one exact span; each string is retained
// as text in its own right. The view keeps key order.
func (r *spanRetainer) json(text, source, part string) (string, bool) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || (trimmed[0] != '{' && trimmed[0] != '[') || !json.Valid([]byte(trimmed)) {
		return "", false
	}
	mark := len(r.out)
	saved := r.next
	decoder := json.NewDecoder(strings.NewReader(trimmed))
	decoder.UseNumber()
	var out bytes.Buffer
	err := r.walkJSON(decoder, &out, source, part, "")
	if err == nil {
		if _, end := decoder.Token(); end != io.EOF {
			err = errors.New("trailing JSON")
		}
	}
	if err != nil {
		r.out, r.next = r.out[:mark], saved
		return "", false
	}
	return out.String(), true
}

func (r *spanRetainer) walkJSON(decoder *json.Decoder, out *bytes.Buffer, source, part, pointer string) error {
	tok, err := decoder.Token()
	if err != nil {
		return err
	}
	switch value := tok.(type) {
	case json.Delim:
		closing := map[json.Delim]byte{'{': '}', '[': ']'}[value]
		out.WriteByte(byte(value))
		for i := 0; decoder.More(); i++ {
			if i > 0 {
				out.WriteByte(',')
			}
			child := fmt.Sprintf("%s/%d", pointer, i)
			if value == '{' {
				key, keyErr := decoder.Token()
				name, isName := key.(string)
				if keyErr != nil || !isName {
					return errors.New("invalid JSON key")
				}
				writeJSONString(out, name)
				out.WriteByte(':')
				child = pointer + "/" + strings.NewReplacer("~", "~0", "/", "~1").Replace(name)
				if name == "data" && r.textKey == source+"|"+part+pointer+"/text" {
					if err = r.dataOnce(decoder, out, source, part, child); err != nil {
						return err
					}
					continue
				}
			}
			if err = r.walkJSON(decoder, out, source, part, child); err != nil {
				return err
			}
		}
		if _, err = decoder.Token(); err != nil {
			return err
		}
		out.WriteByte(closing)
	case string:
		view := r.text(value, source, part+"json:"+pointer+";")
		if strings.HasSuffix(pointer, "/text") {
			r.textKey, r.textValue = source+"|"+part+pointer, value
		}
		writeJSONString(out, view)
	case json.Number:
		writeJSONString(out, r.keep(source, part+"json:"+pointer, value.String()))
	case bool:
		fmt.Fprint(out, value)
	case nil:
		out.WriteString("null")
	}
	return nil
}

func writeJSONString(out *bytes.Buffer, s string) {
	raw, _ := json.Marshal(s)
	out.Write(raw)
}

// dataOnce reads a "data" value after its sibling "text". When both hold the
// same JSON (an exec result carries its JSON both ways) it writes a note in
// its place, so the copy is retained once; a different value is walked.
func (r *spanRetainer) dataOnce(decoder *json.Decoder, out *bytes.Buffer, source, part, pointer string) error {
	var raw json.RawMessage
	if err := decoder.Decode(&raw); err != nil {
		return err
	}
	if sameJSON(raw, r.textValue) {
		writeJSONString(out, "same JSON as text")
		return nil
	}
	inner := json.NewDecoder(bytes.NewReader(raw))
	inner.UseNumber()
	return r.walkJSON(inner, out, source, part, pointer)
}
