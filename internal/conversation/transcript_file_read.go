package conversation

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func hydrateResultFramesFromReader(ctx context.Context, files *TranscriptFiles, frames []seam.ConversationFrame) error {
	if files == nil {
		return nil
	}
	for i := range frames {
		frame := &frames[i]
		if frame.EventKey != "result" {
			continue
		}
		ref, err := files.readTranscriptRef(ctx, string(frame.ConversationID), "result", string(frame.OperationID))
		if err != nil {
			return fmt.Errorf("load canonical result reference %s: %w", frame.OperationID, err)
		}
		payload, err := files.ReadEntry(ctx, string(frame.ConversationID), ref)
		if err != nil {
			return fmt.Errorf("load canonical result body %s: %w", frame.OperationID, err)
		}
		frame.Payload = payload
	}
	return nil
}
