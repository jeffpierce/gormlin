package resultview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// blockBytes is about what a block weighs on the wire.
func blockBytes(b seam.ContentBlock) int {
	const frame = 160 // the keys, ids and times around the content
	n := frame + len(b.Text) + len(b.Data)
	if b.ToolCall != nil {
		n += len(b.ToolCall.Arguments)
	}
	if b.ToolResult != nil {
		n += frame + len(b.ToolResult.Metadata) + resultBytes(b.ToolResult)
	}
	return n
}

// resultBytes is what a tool result weighs on the wire: its text, inline
// data and structured content, nested results included.
func resultBytes(r *seam.ToolResult) int {
	n := len(r.StructuredContent)
	for _, block := range r.Content.Blocks {
		n += len(block.Text) + len(block.Data)
		if block.ToolResult != nil {
			n += resultBytes(block.ToolResult)
		}
	}
	return n
}

// shortenedResult keeps the first preview bytes of a result's text, drops
// inline data and structured content (blocks that point at a stored object
// stay), and ends with a plain sentence saying what was left out.
func shortenedResult(r seam.ToolResult, size, preview int, entryID string) seam.ToolResult {
	room := preview
	var kept []seam.ContentBlock
	for _, block := range r.Content.Blocks {
		if block.ToolResult != nil {
			continue
		}
		block.Data, block.ProviderPart = nil, nil
		if len(block.Text) > room {
			block.Text = cutUTF8(block.Text, room)
		}
		room -= len(block.Text)
		if block.Text != "" || block.URI != "" {
			kept = append(kept, block)
		}
	}
	shown := preview - room
	kept = append(kept, seam.ContentBlock{Type: seam.ContentBlockText,
		Text: fmt.Sprintf("[Output shortened: showing the first %s of %s.]", byteSize(shown), byteSize(size))})
	r.Content = seam.Content{Blocks: kept}
	r.StructuredContent = nil
	r.Metadata = withTruncationMark(r.Metadata, size, shown, entryID)
	return r
}

type truncationMark struct {
	EntryID       string `json:"entry_id,omitempty"`
	OriginalBytes int    `json:"original_bytes"`
	ShownBytes    int    `json:"shown_bytes"`
}

// withTruncationMark adds the marker to a result's metadata. Existing metadata
// that is a JSON object keeps its keys; anything else is kept under
// original_metadata.
func withTruncationMark(existing json.RawMessage, size, shown int, entryID string) json.RawMessage {
	mark, _ := json.Marshal(truncationMark{entryID, size, shown})
	fields := map[string]json.RawMessage{}
	if len(existing) > 0 && json.Unmarshal(existing, &fields) != nil {
		fields = map[string]json.RawMessage{"original_metadata": existing}
	}
	fields[TruncatedKey] = mark
	out, err := json.Marshal(fields)
	if err != nil {
		return existing
	}
	return out
}

// shortenedInput cuts each string in a tool call's arguments that is longer
// than keep, and leaves the rest of the JSON as it was. Arguments that are not
// JSON become one shortened string.
func shortenedInput(raw json.RawMessage, keep int) json.RawMessage {
	var value any
	numbers := json.NewDecoder(bytes.NewReader(raw))
	numbers.UseNumber() // an id in the arguments must read as it was sent
	if numbers.Decode(&value) != nil {
		value = string(raw)
	}
	out, err := json.Marshal(shortenStrings(value, keep))
	if err != nil {
		return json.RawMessage(`"[Input left out of this view.]"`)
	}
	return out
}

func shortenStrings(value any, keep int) any {
	switch v := value.(type) {
	case string:
		if len(v) > keep {
			head := cutUTF8(v, keep)
			return fmt.Sprintf("%s\n[Input shortened: showing the first %s of %s.]", head, byteSize(len(head)), byteSize(len(v)))
		}
	case map[string]any:
		for k, item := range v {
			v[k] = shortenStrings(item, keep)
		}
	case []any:
		for i, item := range v {
			v[i] = shortenStrings(item, keep)
		}
	}
	return value
}

func cutUTF8(s string, n int) string {
	if n <= 0 {
		return ""
	}
	for n > 0 && n < len(s) && !utf8.RuneStart(s[n]) {
		n--
	}
	if n >= len(s) {
		return s
	}
	return s[:n]
}

func byteSize(n int) string {
	switch {
	case n >= 1<<20:
		return fmt.Sprintf("%.1f MB", float64(n)/(1<<20))
	case n >= 1<<10:
		return fmt.Sprintf("%d KB", (n+(1<<9))>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}
