package contextplan

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// labelInboxItems prefixes each inbox item that came from another party or
// carries a source reference with a provenance line. The item's own content is
// passed through unchanged; Gormlin treats its own platform content as the
// operator's, so nothing is quoted or framed.
func labelInboxItems(req seam.DispatchRequest) seam.DispatchRequest {
	projectItems := func(content seam.Content, items []seam.InboxItem) seam.Content {
		if len(items) == 0 {
			return content
		}
		var out seam.Content
		for _, item := range items {
			if item.Origin != "operator" || item.SourceRef != "" {
				label := fmt.Sprintf("Message from %s (inbox item %s)", item.SourceRef, item.ItemID)
				if item.EditedBy != "" {
					label += "; edited by the operator"
				}
				out.Blocks = append(out.Blocks, seam.ContentBlock{Type: seam.ContentBlockText, Text: label + ":\n"})
			}
			out.Blocks = append(out.Blocks, item.Content.Blocks...)
		}
		return out
	}

	if len(req.Command.InboxBatch) > 0 {
		req.Command.Input = projectItems(req.Command.Input, req.Command.InboxBatch)
	}
	req.History.Entries = append([]seam.TranscriptEntry(nil), req.History.Entries...)
	for i := range req.History.Entries {
		entry := &req.History.Entries[i]
		if entry.WorkingTurns == nil && len(entry.InboxItems) > 0 {
			entry.Input = projectItems(entry.Input, entry.InboxItems)
		}
		if entry.WorkingTurns != nil && len(entry.InboxItems) > 0 {
			working := *entry.WorkingTurns
			working.Turns = append([]seam.WorkingTurn(nil), working.Turns...)
			for j := range working.Turns {
				if working.Turns[j].Sequence == 0 {
					working.Turns[j].Content = projectItems(working.Turns[j].Content, entry.InboxItems)
				}
			}
			entry.WorkingTurns = &working
		}
	}
	if req.WorkingTurns != nil && len(req.Command.InboxBatch) > 0 {
		seq := *req.WorkingTurns
		seq.Turns = append([]seam.WorkingTurn(nil), seq.Turns...)
		for i := range seq.Turns {
			if seq.Turns[i].Sequence == 0 {
				seq.Turns[i].Content = projectItems(seq.Turns[i].Content, req.Command.InboxBatch)
			}
		}
		req.WorkingTurns = &seq
	}
	return req
}
