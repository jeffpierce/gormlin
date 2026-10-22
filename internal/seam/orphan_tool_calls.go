package seam

// InterruptedToolResultNotice is the only result text Gormlin writes for a tool
// call that has no recorded outcome at replay time. It states a fact about the
// host, never a tool payload. (Turns settled at commit time keep their own
// wording in RetainedInterruptedContent, which also covers cancellation.)
const InterruptedToolResultNotice = "Tool call interrupted: Gormlin exited before the tool returned a result. No result was recorded."

// OrphanRepair reports what CloseOrphanedToolCalls closed, for the Info log.
type OrphanRepair struct {
	Closed int
	Tools  []string // distinct tool names, bounded
}

// CloseOrphanedToolCalls returns a detached copy of entries in which every
// tool call without a recorded result gets a synthetic is_error result carrying
// InterruptedToolResultNotice. A crash mid-tool leaves such calls; every
// provider's replay (OpenAI Responses most strictly) requires each call to be
// answered. The durable transcript is untouched. The result goes at the end of
// the entry's working turns (or response), which is where a crash leaves it.
func CloseOrphanedToolCalls(entries []TranscriptEntry) ([]TranscriptEntry, OrphanRepair) {
	var repair OrphanRepair
	out := entries
	copied := false
	for i := range entries {
		e := entries[i]
		var blocks []ContentBlock
		switch {
		case e.WorkingTurns != nil:
			for _, t := range e.WorkingTurns.Turns {
				blocks = append(blocks, t.Content.Blocks...)
			}
		case e.Response != nil:
			blocks = e.Response.Blocks
		}
		closing := orphanResults(blocks, &repair)
		if len(closing) == 0 {
			continue
		}
		if !copied {
			out = append([]TranscriptEntry(nil), entries...)
			copied = true
		}
		if e.WorkingTurns != nil {
			w := *e.WorkingTurns
			w.Turns = append([]WorkingTurn(nil), w.Turns...)
			seq := uint64(0)
			if n := len(w.Turns); n > 0 {
				seq = w.Turns[n-1].Sequence
			}
			w.Turns = append(w.Turns, WorkingTurn{Sequence: seq + 1, Role: WorkingTurnUser, Content: Content{Blocks: closing}})
			out[i].WorkingTurns = &w
		} else {
			c := Content{Blocks: append(append([]ContentBlock(nil), e.Response.Blocks...), closing...)}
			out[i].Response = &c
		}
	}
	return out, repair
}

func orphanResults(blocks []ContentBlock, repair *OrphanRepair) []ContentBlock {
	answered := map[OpaqueID]bool{}
	for _, b := range blocks {
		if b.Type == ContentBlockToolResult && b.ToolResult != nil {
			answered[b.ToolResult.ToolCallID] = true
		}
	}
	var closing []ContentBlock
	for _, b := range blocks {
		if b.Type != ContentBlockToolUse || b.ToolCall == nil || b.ToolCall.ID == "" || answered[b.ToolCall.ID] {
			continue
		}
		answered[b.ToolCall.ID] = true
		closing = append(closing, ContentBlock{Type: ContentBlockToolResult, ToolResult: &ToolResult{
			ToolCallID: b.ToolCall.ID, Content: TextContent(InterruptedToolResultNotice), IsError: true}})
		repair.Closed++
		if len(repair.Tools) < 16 {
			repair.Tools = appendDistinct(repair.Tools, b.ToolCall.Name)
		}
	}
	return closing
}

func appendDistinct(list []string, name string) []string {
	for _, have := range list {
		if have == name {
			return list
		}
	}
	return append(list, name)
}
