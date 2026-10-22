package introspect

import (
	"fmt"
	"strings"
	"unicode/utf8"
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

func runRead(input []Turn, source string, requested []int) (map[string]interface{}, error) {
	if len(requested) == 0 {
		return nil, fmt.Errorf("turns is required for read mode; pass turn numbers from index")
	}
	seen := map[int]bool{}
	uniqueTurns := make([]int, 0, len(requested))
	for _, n := range requested {
		if !seen[n] {
			seen[n] = true
			uniqueTurns = append(uniqueTurns, n)
		}
	}
	if len(uniqueTurns) > maxTurnsPerRead {
		return nil, fmt.Errorf("read mode accepts at most %d turns per call; requested %d", maxTurnsPerRead, len(uniqueTurns))
	}
	turns := buildTurns(input)
	byNumber := make(map[int]turn, len(turns))
	for _, t := range turns {
		byNumber[t.number] = t
	}
	budget := maxReadRunes
	truncated := false
	missing := make([]int, 0)
	entries := make([]readEntry, 0, len(uniqueTurns))
	for _, n := range uniqueTurns {
		t, ok := byNumber[n]
		if !ok {
			missing = append(missing, n)
			continue
		}
		if !hasThinking(t) {
			entries = append(entries, readEntry{Turn: n, Anchor: t.anchor, Blocks: []readBlock{}, Note: "no reasoning blocks recorded for this turn"})
			continue
		}
		blocks, used, hit := renderBlocks(t, budget)
		budget -= used
		if budget < 0 {
			budget = 0
		}
		truncated = truncated || hit
		entries = append(entries, readEntry{Turn: n, Anchor: t.anchor, Interrupted: t.interrupted, Blocks: blocks})
	}
	result := map[string]interface{}{"mode": "read", "source": source, "requested_turns": uniqueTurns, "turns": entries, "truncated": truncated, "text": renderReadText(source, entries, missing, truncated)}
	if len(missing) > 0 {
		result["not_found"] = missing
	}
	return result, nil
}

func renderBlocks(t turn, budget int) ([]readBlock, int, bool) {
	out := make([]readBlock, 0, len(t.blocks))
	used := 0
	hit := false
	for i, b := range t.blocks {
		if b.redacted {
			text := b.placeholder
			if text == "" {
				text = redactedPlaceholder(b.signatureLength)
			}
			out = append(out, readBlock{Index: i, Type: "redacted", Text: text})
			continue
		}
		remaining := budget - used
		if remaining <= 0 {
			out = append(out, readBlock{Index: i, Type: "thinking", Text: "[thinking omitted: the 20000 rune output cap was reached]", Truncated: true})
			hit = true
			continue
		}
		runes := []rune(b.text)
		if len(runes) > remaining {
			out = append(out, readBlock{Index: i, Type: "thinking", Text: string(runes[:remaining]) + fmt.Sprintf("…[truncated: %d more runes]", len(runes)-remaining), Truncated: true})
			used = budget
			hit = true
			continue
		}
		used += utf8.RuneCountInString(b.text)
		out = append(out, readBlock{Index: i, Type: "thinking", Text: b.text})
	}
	return out, used, hit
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
		sb.WriteString("[TRUNCATED: output reached the 20000 rune cap - request fewer turns to see the rest]\n")
	}
	return strings.TrimRight(sb.String(), "\n")
}
