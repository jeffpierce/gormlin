package contextplan

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The summary source as the v1 views wrote it (ef0e2c986 and earlier). Saved
// summary cursors index these exact bytes, so they never change; the
// attributed view is in source_attributed.go.

func marshalSource(prior string, rows []any, summarized []seam.ContextSummarizedTurn) string {
	obj := map[string]any{"prior_summary": prior, "removed_source_data": rows, "summarized_turns": summarized}
	raw, _ := json.Marshal(obj)
	return string(raw)
}
func sourceEntry(e seam.TranscriptEntry) any {
	out := map[string]any{"kind": "committed_entry", "generation": e.ConversationGeneration, "operation_id": e.OperationID}
	if e.WorkingTurns != nil {
		out["turn_data"] = sourceTurns(e.WorkingTurns.Turns)
	} else {
		out["user_data"] = textData(e.Input)
		out["assistant_data"] = textData(derefContent(e.Response))
	}
	return out
}
func derefContent(c *seam.Content) seam.Content {
	if c == nil {
		return seam.Content{}
	}
	return *c
}
func sourceTurns(ts []seam.WorkingTurn) any {
	rows := make([]any, 0, len(ts))
	for _, t := range ts {
		rows = append(rows, map[string]any{"sequence": t.Sequence, "role": t.Role, "quoted_data": textData(t.Content)})
	}
	return rows
}
func textData(c seam.Content) []map[string]string {
	out := make([]map[string]string, 0, len(c.Blocks))
	for _, b := range c.Blocks {
		if b.Type == seam.ContentBlockText || b.Type == seam.ContentBlockReasoning {
			out = append(out, map[string]string{"type": string(b.Type), "text": b.Text})
		} else if raw, err := json.Marshal(b); err == nil {
			out = append(out, map[string]string{"type": "quoted_structured_data", "text": string(raw)})
		}
	}
	return out
}
