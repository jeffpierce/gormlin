package conversation

import (
	"encoding/json"
	"fmt"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// historyTruncatedKey marks, in a tool result's metadata, that a history page
// carries only the start of its output. The UI shows a "show full output"
// control for it and reads the whole result back (journal_history_expand.go).
const historyTruncatedKey = "history_truncated"

// trimWorkingTurns returns the sequence with each tool result larger than
// historyResultKeepBytes cut to a preview and a marker, and how many were cut.
// The input is shared with the parsed transcript and is never written: only the
// slices on the way to a cut result are copied.
func trimWorkingTurns(in *seam.WorkingTurnSequence) (*seam.WorkingTurnSequence, int) {
	if in == nil {
		return nil, 0
	}
	var out *seam.WorkingTurnSequence
	cut := 0
	for ti, turn := range in.Turns {
		var blocks []seam.ContentBlock
		for bi, block := range turn.Content.Blocks {
			if block.Type != seam.ContentBlockToolResult || block.ToolResult == nil {
				continue
			}
			size := toolResultBytes(block.ToolResult)
			if size <= historyResultKeepBytes {
				continue
			}
			if out == nil {
				copied := *in
				copied.Turns = append([]seam.WorkingTurn(nil), in.Turns...)
				out = &copied
			}
			if blocks == nil {
				blocks = append([]seam.ContentBlock(nil), turn.Content.Blocks...)
			}
			short := shortenedResult(*block.ToolResult, size)
			block.ToolResult = &short
			blocks[bi] = block
			cut++
		}
		if blocks != nil {
			out.Turns[ti].Content = seam.Content{Blocks: blocks}
		}
	}
	if out == nil {
		return in, 0
	}
	return out, cut
}

// toolResultBytes is what a tool result weighs on the wire: its text, inline
// data and structured content, nested results included.
func toolResultBytes(r *seam.ToolResult) int {
	n := len(r.StructuredContent)
	for _, block := range r.Content.Blocks {
		n += len(block.Text) + len(block.Data)
		if block.ToolResult != nil {
			n += toolResultBytes(block.ToolResult)
		}
	}
	return n
}

// shortenedResult keeps the first historyResultPreviewBytes of a result's text,
// drops inline data and structured content (blocks that point at a stored
// object stay), and ends with a plain sentence saying what was left out.
func shortenedResult(r seam.ToolResult, size int) seam.ToolResult {
	room := historyResultPreviewBytes
	var kept []seam.ContentBlock
	for _, block := range r.Content.Blocks {
		if block.ToolResult != nil {
			continue
		}
		block.Data = nil
		if len(block.Text) > room {
			block.Text = cutUTF8(block.Text, room)
		}
		room -= len(block.Text)
		if block.Text != "" || block.URI != "" {
			kept = append(kept, block)
		}
	}
	shown := historyResultPreviewBytes - room
	kept = append(kept, seam.ContentBlock{Type: seam.ContentBlockText,
		Text: fmt.Sprintf("[Output shortened: showing the first %s of %s.]", byteSize(shown), byteSize(size))})
	r.Content = seam.Content{Blocks: kept}
	r.StructuredContent = nil
	r.Metadata = withTruncationMark(r.Metadata, size, shown)
	return r
}

// withTruncationMark adds the marker to a result's metadata. Existing metadata
// that is a JSON object keeps its keys; anything else is kept under
// original_metadata.
func withTruncationMark(existing json.RawMessage, size, shown int) json.RawMessage {
	mark, _ := json.Marshal(map[string]int{"original_bytes": size, "shown_bytes": shown})
	fields := map[string]json.RawMessage{}
	if len(existing) > 0 && json.Unmarshal(existing, &fields) != nil {
		fields = map[string]json.RawMessage{"original_metadata": existing}
	}
	fields[historyTruncatedKey] = mark
	out, err := json.Marshal(fields)
	if err != nil {
		return existing
	}
	return out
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

// rendersFromWorkingTurns is true when the transcript draws an entry from its
// working turns and never reads its Response: a turn after the accepted input
// (sequence 0) that has content blocks. It mirrors workingResponseContent in
// frontend/src/shell/transcriptInbox.ts, which entryRows
// (transcriptCanonical.ts) consults before the entry's Response.
func rendersFromWorkingTurns(working *seam.WorkingTurnSequence) bool {
	if working == nil {
		return false
	}
	for _, turn := range working.Turns {
		if turn.Sequence != 0 && len(turn.Content.Blocks) > 0 {
			return true
		}
	}
	return false
}
