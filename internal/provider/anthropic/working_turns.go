package anthropic

import "github.com/jeffpierce/gormlin/internal/seam"

// TurnsFromWorkingSequence translates the host-owned ordinary working context
// without assigning roles from block types. Each retained row is an explicit
// provider turn; its order and role are part of the host's canonical history.
// The returned content is detached from the sequence so request translation
// cannot mutate the host-owned working context through shared slices/pointers.
func TurnsFromWorkingSequence(sequence seam.WorkingTurnSequence) []Turn {
	turns := make([]Turn, 0, len(sequence.Turns))
	for _, workingTurn := range sequence.Turns {
		turns = append(turns, Turn{
			Role:    string(workingTurn.Role),
			Content: cloneContent(workingTurn.Content),
		})
	}
	return turns
}

// cloneContent copies the canonical content graph used by provider request
// translation. Raw payloads and nested tool content are copied too, so callers
// may append/coalesce blocks without changing the retained working sequence.
func cloneContent(content seam.Content) seam.Content {
	cloned := seam.Content{Blocks: make([]seam.ContentBlock, len(content.Blocks))}
	for i, block := range content.Blocks {
		cloned.Blocks[i] = block
		cloned.Blocks[i].Data = cloneRaw(block.Data)
		if block.ToolCall != nil {
			call := *block.ToolCall
			call.Arguments = cloneRaw(call.Arguments)
			cloned.Blocks[i].ToolCall = &call
		}
		if block.ToolResult != nil {
			result := *block.ToolResult
			result.Content = cloneContent(result.Content)
			if block.ToolResult.DurationMS != nil {
				duration := *block.ToolResult.DurationMS
				result.DurationMS = &duration
			}
			if block.ToolResult.StartedAt != nil {
				started := *block.ToolResult.StartedAt
				result.StartedAt = &started
			}
			if block.ToolResult.CompletedAt != nil {
				completed := *block.ToolResult.CompletedAt
				result.CompletedAt = &completed
			}
			cloned.Blocks[i].ToolResult = &result
		}
	}
	return cloned
}

func cloneRaw(raw []byte) []byte {
	if raw == nil {
		return nil
	}
	return append([]byte(nil), raw...)
}
