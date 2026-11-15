package introspect

import (
	"fmt"
	"strings"
)

type indexEntry struct {
	Turn           int      `json:"turn"`
	Anchor         string   `json:"anchor"`
	Interrupted    bool     `json:"interrupted,omitempty"`
	ThinkingBlocks int      `json:"thinking_blocks"`
	ThinkingChars  int      `json:"thinking_chars"`
	RedactedBlocks int      `json:"redacted_blocks"`
	Tools          []string `json:"tools,omitempty"`
}
type readBlock struct {
	Index     int    `json:"index"`
	Type      string `json:"type"`
	Text      string `json:"text"`
	Truncated bool   `json:"truncated,omitempty"`
	Offset    int    `json:"rune_offset"`
}
type readEntry struct {
	Turn        int         `json:"turn"`
	Anchor      string      `json:"anchor"`
	Interrupted bool        `json:"interrupted,omitempty"`
	Blocks      []readBlock `json:"blocks"`
	Note        string      `json:"note,omitempty"`
}

func runIndex(input []Turn, source, filter string) map[string]interface{} {
	turns := buildTurns(input)
	f := strings.ToLower(strings.TrimSpace(filter))
	entries := make([]indexEntry, 0)
	for _, t := range turns {
		if !hasThinking(t) || (f != "" && !matches(t, f)) {
			continue
		}
		entries = append(entries, indexEntry{Turn: t.number, Anchor: t.anchor, Interrupted: t.interrupted, ThinkingBlocks: len(t.blocks), ThinkingChars: charCount(t), RedactedBlocks: redactedCount(t), Tools: unique(t.tools)})
	}
	var text strings.Builder
	fmt.Fprintf(&text, "%d turn(s) with recorded thinking (of %d total) - source: %s", len(entries), len(turns), source)
	if f != "" {
		fmt.Fprintf(&text, " - filter %q", filter)
	}
	text.WriteByte('\n')
	if len(entries) == 0 {
		text.WriteString("No matching turns have recorded thinking. Thinking is only recorded when the provider supplied reasoning blocks for the turn.")
	} else {
		for _, e := range entries {
			fmt.Fprintf(&text, "turn %d · %d block(s) · %d chars", e.Turn, e.ThinkingBlocks, e.ThinkingChars)
			if e.Interrupted {
				text.WriteString(" · INTERRUPTED")
			}
			if e.RedactedBlocks > 0 {
				fmt.Fprintf(&text, " (%d redacted)", e.RedactedBlocks)
			}
			if len(e.Tools) > 0 {
				fmt.Fprintf(&text, " · tools: %s", strings.Join(e.Tools, ", "))
			}
			fmt.Fprintf(&text, " · %q\n", e.Anchor)
		}
		text.WriteString("Read reasoning with {\"mode\":\"read\",\"turns\":[...]}; max 20 turns and 20000 runes per call.")
	}
	return map[string]interface{}{"mode": "index", "source": source, "total_turns": len(turns), "turn_count": len(entries), "turns": entries, "text": strings.TrimRight(text.String(), "\n")}
}

func renderReadText(source string, entries []readEntry, missing []int, truncated bool) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "reading %d turn(s) - source: %s\n", len(entries), source)
	for _, e := range entries {
		label := ""
		if e.Interrupted {
			label = " · INTERRUPTED"
		}
		fmt.Fprintf(&sb, "▶ turn %d%s · anchor: %q\n", e.Turn, label, e.Anchor)
		if e.Note != "" {
			fmt.Fprintf(&sb, "(%s)\n", e.Note)
			continue
		}
		for _, b := range e.Blocks {
			fmt.Fprintf(&sb, "[block %d · %s]\n%s\n", b.Index, b.Type, b.Text)
		}
	}
	if len(missing) > 0 {
		fmt.Fprintf(&sb, "not found (no such turn): %v\n", missing)
	}
	if truncated {
		sb.WriteString("[TRUNCATED: output reached the 20000 rune cap - repeat the same turns with next_cursor to continue]\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}
