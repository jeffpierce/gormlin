package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func appendCommittedResult(ctx context.Context, req CommitRequest, commit CommitResult) error {
	if len(req.Result) == 0 {
		return nil
	}
	var result seam.Result
	if err := json.Unmarshal(req.Result, &result); err != nil {
		return err
	}
	result.ConversationHeadID = seam.OpaqueID(commit.NewHead.HeadID)
	result.ConversationGeneration = int(commit.NewHead.Generation)
	return appendTerminalResultWithFiles(ctx, result, req.TranscriptFiles, digestID(string(req.Result)), req.SentKeyframe, req.HostPromptAppends)
}

// appendTerminalResultWithFiles writes the terminal result as a line in the
// conversation's transcript (the turn is committed when that line is written)
// and keeps the result frame for attached surfaces in the in-process journal.
func appendTerminalResultWithFiles(ctx context.Context, result seam.Result, files *TranscriptFiles, inputDigest string, keyframe *string, appends []seam.HostPromptAppend) error {
	files, err := settledFiles(files)
	if err != nil {
		return err
	}
	fullPayload, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if inputDigest == "" {
		inputDigest = digestID(string(fullPayload))
	}
	accepted := uncommittedTurnInput(result)
	if _, err := files.AppendResult(ctx, string(result.ConversationID), string(result.OperationID), int64(result.ConversationGeneration), inputDigest, fullPayload, keyframe, appends, accepted); err != nil {
		return fmt.Errorf("append canonical terminal result body: %w", err)
	}
	if len(accepted) > 0 {
		slog.Debug("conversation.turn_input.persisted", "module", "conversation", "operation_id", result.OperationID,
			"conversation_id", result.ConversationID, "outcome", result.Outcome, "accepted_bytes", len(accepted))
	}
	return appendTerminalResult(ctx, result, files)
}

// appendTerminalResult keeps the result frame of an in-process operation.
// An operation with no intent has no attached surface to deliver to.
func appendTerminalResult(ctx context.Context, result seam.Result, fileManagers ...*TranscriptFiles) error {
	if _, ok := dispatchIntentFor(string(result.OperationID)); !ok {
		return nil
	}
	result.Delivery = nil
	payload, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = appendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: result.ConversationID},
		OperationID: result.OperationID, SchemaVersion: seam.SchemaResult, EventKey: "result", Payload: payload, CreatedAt: result.CreatedAt}, fileManagers...)
	return err
}

// RecordTerminal composes non-completed result delivery with its outcome.
func (s *Store) RecordTerminal(ctx context.Context, rec seam.Receipt, result seam.Result) error {
	return recordNonCompleted(ctx, s.homes, s.log, string(rec.OperationID), string(rec.ReceiptID), string(rec.Outcome),
		RecordReceiptCoordinates{ConversationID: string(rec.Causal.ConversationID), CommandID: string(rec.CommandID), MessageID: string(rec.Causal.MessageID)},
		&result, s.transcriptFiles)
}
