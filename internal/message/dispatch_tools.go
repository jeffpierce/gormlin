package message

import (
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func toolCallsForRegistry(calls []seam.ToolCall) []tools.ToolCall {
	if len(calls) == 0 {
		return nil
	}
	out := make([]tools.ToolCall, 0, len(calls))
	for _, c := range calls {
		out = append(out, tools.ToolCall{ID: string(c.ID), IDSource: c.IDSource, Name: c.Name, Arguments: c.Arguments, Index: c.Index})
	}
	return out
}
