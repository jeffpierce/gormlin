package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// validateTerminalFrameTx checks a terminal frame names its own operation.
func validateTerminalFrameTx(_ context.Context, _ *ledger.WriteTx, frame seam.ConversationFrame) error {
	var result seam.Result
	if err := json.Unmarshal(frame.Payload, &result); err != nil {
		return err
	}
	if frame.SchemaVersion != seam.SchemaResult || result.OperationID != frame.OperationID || result.ConversationID != frame.ConversationID {
		return journalError(seam.CodeProtocolUnqualified, "terminal_frame_mismatch", "Terminal frame identity does not match its operation.")
	}
	return nil
}

func appendCommittedResultTx(ctx context.Context, tx *ledger.WriteTx, req CommitRequest, commit CommitResult) error {
	if len(req.Result) == 0 {
		return nil
	}
	var result seam.Result
	if err := json.Unmarshal(req.Result, &result); err != nil {
		return err
	}
	result.ConversationHeadID = seam.OpaqueID(commit.NewHead.HeadID)
	result.ConversationGeneration = int(commit.NewHead.Generation)
	return appendTerminalResultWithFilesTx(ctx, tx, result, req.TranscriptFiles, digestID(string(req.Result)), req.SentKeyframe, req.HostPromptAppends)
}

// appendTerminalResultWithFilesTx writes the terminal result as a line in the
// conversation's transcript (the turn is committed when that line is written)
// and keeps the result frame for attached surfaces in the in-process journal.
func appendTerminalResultWithFilesTx(ctx context.Context, tx *ledger.WriteTx, result seam.Result, files *TranscriptFiles, inputDigest string, keyframe *string, appends []seam.HostPromptAppend) error {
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
	if _, err := files.AppendResult(ctx, string(result.ConversationID), string(result.OperationID), int64(result.ConversationGeneration), inputDigest, fullPayload, keyframe, appends); err != nil {
		return fmt.Errorf("append canonical terminal result body: %w", err)
	}
	return appendTerminalResultTx(ctx, tx, result, files)
}

// appendTerminalResultTx keeps the result frame of an in-process operation.
// An operation with no intent has no attached surface to deliver to.
func appendTerminalResultTx(ctx context.Context, tx *ledger.WriteTx, result seam.Result, fileManagers ...*TranscriptFiles) error {
	if _, ok := dispatchIntentFor(string(result.OperationID)); !ok {
		return nil
	}
	result.Delivery = nil
	payload, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = appendFrameTx(ctx, tx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: result.ConversationID},
		OperationID: result.OperationID, SchemaVersion: seam.SchemaResult, EventKey: "result", Payload: payload, CreatedAt: result.CreatedAt}, fileManagers...)
	return err
}

// RecordTerminal composes non-completed result delivery with its outcome.
func (s *Store) RecordTerminal(ctx context.Context, rec seam.Receipt, result seam.Result) error {
	receiptJSON, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return recordReceiptWithResult(ctx, s.ledger, s.log, string(rec.OperationID), string(rec.ReceiptID), string(rec.Outcome), receiptJSON, string(rec.Outcome),
		RecordReceiptCoordinates{ConversationID: string(rec.Causal.ConversationID), CommandID: string(rec.CommandID), MessageID: string(rec.Causal.MessageID)},
		revisionValue(rec.ConfigRevision), &result, s.transcriptFiles)
}
