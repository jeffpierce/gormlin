// Package resultview makes the bounded copy of a finished turn that the
// process keeps and the UI draws. The transcript file keeps every byte; this
// copy carries the start of each long tool output and a marker, and the UI
// reads the whole output back when somebody asks for it.
package resultview

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// TruncatedKey marks, in a tool result's metadata, that the copy carries
	// only the start of its output. The UI shows a "show full output" control
	// for it and reads the whole result back (journal_history_expand.go).
	TruncatedKey = "history_truncated"
	// KeepBytes is the longest tool output that is always kept whole; a longer
	// one goes out as its first PreviewBytes plus the marker.
	KeepBytes    = 16 << 10
	PreviewBytes = 4 << 10
	// MaxBytes is what one turn's copy may weigh before it is cut harder. A
	// turn can make thousands of tool calls, so a limit per output alone does
	// not bound it: one turn of 2026-12-15 was 57 MB.
	MaxBytes = 2 << 20
	// hardMaxBytes is where the calls themselves, cut as hard as they go, are
	// too many to list. It stays under seam.MaxJournalPayload.
	hardMaxBytes = 5 << 20
)

// level is one strength of shortening. A tool output longer than keep is cut
// to preview; a tool call's arguments are left alone while input is 0, else
// each string in them longer than input is cut to it.
type level struct{ keep, preview, input int }

var levels = []level{
	{KeepBytes, PreviewBytes, 0},
	{KeepBytes, PreviewBytes, KeepBytes},
	{4 << 10, 1 << 10, 4 << 10},
	{1 << 10, 512, 1 << 10},
	{256, 128, 256},
}

// Options says how a turn is shortened.
type Options struct {
	// EntryID is the saved line the turn is read back from. It goes into each
	// marker, for a copy that reaches the UI outside a history item.
	EntryID string
	// Whole is the one tool call somebody asked for in full. It is never cut or
	// left out, and the limits are for the rest of the turn: it does not count
	// against them, so its own size cannot remove it.
	Whole seam.OpaqueID
}

func (o Options) wants(b seam.ContentBlock) bool {
	return o.Whole != "" && (b.ToolCall != nil && b.ToolCall.ID == o.Whole || b.ToolResult != nil && b.ToolResult.ToolCallID == o.Whole)
}

// Cut says what one shortening left out.
type Cut struct {
	Results, Inputs int
	Bytes           int // what the copy weighs, about, without Options.Whole
	Level           int // how hard it was cut; 0 is the ordinary cut
}

// Turn returns a turn's response and working turns within about MaxBytes, plus
// the call Options.Whole names. The inputs are shared with the parsed
// transcript and are never written: only the slices on the way to a cut block
// are copied.
func Turn(response *seam.Content, working *seam.WorkingTurnSequence, opt Options) (*seam.Content, *seam.WorkingTurnSequence, Cut) {
	var cut Cut
	outResponse, outWorking := response, working
	for n, l := range levels {
		cut = Cut{Level: n}
		outResponse, outWorking = shortenContent(response, l, opt, &cut), shortenWorking(working, l, opt, &cut)
		if cut.Bytes <= MaxBytes {
			return outResponse, outWorking, cut
		}
	}
	if cut.Bytes > hardMaxBytes {
		cut = Cut{Level: len(levels)}
		outResponse = withoutTools(outResponse, opt, &cut)
		if outWorking != nil {
			copied := *outWorking
			copied.Turns = append([]seam.WorkingTurn(nil), outWorking.Turns...)
			for i := range copied.Turns {
				copied.Turns[i].Content = *withoutTools(&copied.Turns[i].Content, opt, &cut)
			}
			outWorking = &copied
		}
	}
	return outResponse, outWorking, cut
}

// withoutTools is the content with its tool calls counted instead of listed,
// except the one opt asks for.
func withoutTools(in *seam.Content, opt Options, cut *Cut) *seam.Content {
	if in == nil {
		return nil
	}
	out, dropped := &seam.Content{}, 0
	for _, block := range in.Blocks {
		if opt.wants(block) {
			out.Blocks = append(out.Blocks, block)
			continue
		}
		switch block.Type {
		case seam.ContentBlockToolUse:
			dropped++
			cut.Inputs++
			continue
		case seam.ContentBlockToolResult:
			cut.Results++
			continue
		}
		out.Blocks = append(out.Blocks, block)
		cut.Bytes += blockBytes(block)
	}
	if dropped > 0 {
		out.Blocks = append([]seam.ContentBlock{{Type: seam.ContentBlockText,
			Text: fmt.Sprintf("[%d tool calls are left out of this view; they are in the saved transcript.]", dropped)}}, out.Blocks...)
	}
	return out
}

// Result is r with its response and working turns shortened.
func Result(r seam.Result, opt Options) (seam.Result, Cut) {
	var cut Cut
	r.Response, r.WorkingTurns, cut = Turn(r.Response, r.WorkingTurns, opt)
	return r, cut
}

// ToolResult is one tool's output as a running turn shows it: kept whole up to
// KeepBytes, else its start and the marker. The marker names no saved line,
// because the turn has none until it ends.
func ToolResult(r seam.ToolResult) seam.ToolResult {
	if size := resultBytes(&r); size > KeepBytes {
		return shortenedResult(r, size, PreviewBytes, "")
	}
	return r
}

// Text is a long text cut to PreviewBytes; one within KeepBytes is kept whole.
func Text(s string) string {
	if len(s) <= KeepBytes {
		return s
	}
	return cutUTF8(s, PreviewBytes)
}

// RendersFromWorkingTurns is true when the transcript draws an entry from its
// working turns and never reads its Response: a turn after the accepted input
// (sequence 0) that has content blocks. It mirrors workingResponseContent in
// frontend/src/shell/transcriptInbox.ts, which entryRows
// (transcriptCanonical.ts) consults before the entry's Response.
func RendersFromWorkingTurns(working *seam.WorkingTurnSequence) bool {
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

func shortenContent(in *seam.Content, l level, opt Options, cut *Cut) *seam.Content {
	if in == nil {
		return nil
	}
	blocks, changed := shortenBlocks(in.Blocks, l, opt, cut)
	if !changed {
		return in
	}
	return &seam.Content{Blocks: blocks}
}

func shortenWorking(in *seam.WorkingTurnSequence, l level, opt Options, cut *Cut) *seam.WorkingTurnSequence {
	if in == nil {
		return nil
	}
	var out *seam.WorkingTurnSequence
	for i, turn := range in.Turns {
		blocks, changed := shortenBlocks(turn.Content.Blocks, l, opt, cut)
		if !changed {
			continue
		}
		if out == nil {
			copied := *in
			copied.Turns = append([]seam.WorkingTurn(nil), in.Turns...)
			out = &copied
		}
		out.Turns[i].Content = seam.Content{Blocks: blocks}
	}
	if out == nil {
		return in
	}
	return out
}

// shortenBlocks returns the blocks with long tool outputs and inputs cut and
// provider replay state left out (a signature can be tens of megabytes, and
// only the saved transcript is replayed). changed is false when the input can
// be used as it is.
func shortenBlocks(in []seam.ContentBlock, l level, opt Options, cut *Cut) (out []seam.ContentBlock, changed bool) {
	set := func(i int, block seam.ContentBlock) {
		if out == nil {
			out = append([]seam.ContentBlock(nil), in...)
		}
		out[i], changed = block, true
	}
	for i, block := range in {
		if block.ProviderPart != nil {
			block.ProviderPart = nil
			set(i, block)
		}
		if opt.wants(block) {
			continue
		}
		if r := block.ToolResult; block.Type == seam.ContentBlockToolResult && r != nil {
			if size := resultBytes(r); size > l.keep {
				short := shortenedResult(*r, size, l.preview, opt.EntryID)
				block.ToolResult = &short
				set(i, block)
				cut.Results++
			}
		}
		if c := block.ToolCall; l.input > 0 && c != nil && len(c.Arguments) > l.input {
			short := *c
			short.Arguments = shortenedInput(c.Arguments, l.input)
			block.ToolCall = &short
			set(i, block)
			cut.Inputs++
		}
		cut.Bytes += blockBytes(block)
	}
	if !changed {
		return in, false
	}
	return out, true
}
