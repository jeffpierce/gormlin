package introspect

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"
)

// Both the structured blocks and human-readable rendering count toward the
// wire cap. Trimming always returns a cursor to the first omitted rune/block.
func capThinkingPage(result map[string]interface{}, entries []readEntry, missing []int, source string, selected []int, digest string) (map[string]interface{}, error) {
	fits := func() (bool, error) {
		result["turns"] = entries
		result["text"] = renderReadText(source, entries, missing, result["truncated"] == true)
		data, err := json.Marshal(result)
		return utf8.RuneCount(data) <= maxReadRunes, err
	}
	for {
		ok, err := fits()
		if err != nil {
			return nil, fmt.Errorf("encode thinking page: %w", err)
		}
		if ok {
			return result, nil
		}
		if len(entries) == 0 {
			return nil, fmt.Errorf("thinking page metadata exceeds output cap")
		}
		last := &entries[len(entries)-1]
		pos := 0
		for selected[pos] != last.Turn {
			pos++
		}
		result["truncated"] = true
		if len(last.Blocks) == 0 {
			result["next_cursor"] = encodeThinkingCursor(thinkingCursor{digest, pos, 0, 0})
			entries = entries[:len(entries)-1]
			continue
		}
		b := &last.Blocks[len(last.Blocks)-1]
		runes := []rune(b.Text)
		low, high, best := 0, len(runes)-1, -1
		for low <= high {
			count := low + (high-low)/2
			b.Text, b.Truncated = string(runes[:count]), true
			result["next_cursor"] = encodeThinkingCursor(thinkingCursor{digest, pos, b.Index, b.Offset + count})
			ok, err := fits()
			if err != nil {
				return nil, err
			}
			if ok {
				best, low = count, count+1
			} else {
				high = count - 1
			}
		}
		if best >= 0 {
			b.Text, b.Truncated = string(runes[:best]), true
			result["next_cursor"] = encodeThinkingCursor(thinkingCursor{digest, pos, b.Index, b.Offset + best})
			if _, err := fits(); err != nil {
				return nil, err
			}
			return result, nil
		}
		result["next_cursor"] = encodeThinkingCursor(thinkingCursor{digest, pos, b.Index, b.Offset})
		last.Blocks = last.Blocks[:len(last.Blocks)-1]
	}
}
