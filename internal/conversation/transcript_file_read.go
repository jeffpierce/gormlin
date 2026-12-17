package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/resultview"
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
		if frame.Payload, err = resultFrameView(payload, ref.EntryID); err != nil {
			return fmt.Errorf("read canonical result body %s: %w", frame.OperationID, err)
		}
	}
	return nil
}

// resultFrameView is a saved result as its live frame carries it.
func resultFrameView(saved json.RawMessage, entryID string) (json.RawMessage, error) {
	var result seam.Result
	if err := json.Unmarshal(saved, &result); err != nil {
		return nil, err
	}
	result, _ = resultview.Result(result, resultview.Options{EntryID: entryID})
	return json.Marshal(result)
}
