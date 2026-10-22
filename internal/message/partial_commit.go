package message

import "github.com/jeffpierce/gormlin/internal/seam"

func retainedPartial(blocks []seam.ContentBlock, calls []seam.ToolCall, failure seam.TypedError) seam.Content {
	return seam.RetainedInterruptedContent(blocks, calls, failure)
}
