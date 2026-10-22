package contextplan

import "github.com/jeffpierce/gormlin/internal/seam"

type cohort struct{ start, end int }

// closedCohorts returns safe contiguous-prefix boundaries after accepted
// sequence zero. Ordinary text and delivered control rows may be summarized;
// pending control rows and incomplete or orphaned tool cohorts stop the scan.
func closedCohorts(s seam.WorkingTurnSequence) (seam.WorkingTurnSequence, []cohort) {
	var out []cohort
	start := 0
	for start < len(s.Turns) && s.Turns[start].Sequence == 0 {
		start++
	}
	pending := map[seam.OpaqueID]int{}
	for i := start; i < len(s.Turns); i++ {
		t := s.Turns[i]
		if t.Sequence == 0 || !controlLinksDelivered(t.ControlLinks) {
			break
		}
		uses := toolIDs(t.Content, seam.ContentBlockToolUse)
		results := toolIDs(t.Content, seam.ContentBlockToolResult)
		barrier := false
		for _, id := range uses {
			if id == "" {
				barrier = true
				break
			}
			pending[id]++
		}
		if barrier {
			break
		}
		for _, id := range results {
			if pending[id] == 0 {
				barrier = true
				break
			}
			pending[id]--
			if pending[id] == 0 {
				delete(pending, id)
			}
		}
		if barrier {
			break
		}
		if len(pending) == 0 {
			out = append(out, cohort{start, i + 1})
		}
	}
	return s, out
}

func controlLinksDelivered(links []seam.WorkingTurnControlLink) bool {
	for _, link := range links {
		switch link.InboxDeliveryState {
		case "delivered", "handed_to_provider":
		default:
			return false
		}
	}
	return true
}
func toolIDs(c seam.Content, kind seam.ContentBlockType) []seam.OpaqueID {
	var ids []seam.OpaqueID
	for _, b := range c.Blocks {
		if b.Type == kind && kind == seam.ContentBlockToolUse && b.ToolCall != nil {
			ids = append(ids, b.ToolCall.ID)
		}
		if b.Type == kind && kind == seam.ContentBlockToolResult && b.ToolResult != nil {
			ids = append(ids, b.ToolResult.ToolCallID)
		}
	}
	return ids
}
