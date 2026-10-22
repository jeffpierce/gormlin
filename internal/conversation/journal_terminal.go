package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A failed terminal transaction cannot be turned into a seemingly durable
// outcome by the later best-effort UI delivery path retrying AppendFrame.
func validateTerminalFrameTx(ctx context.Context, tx *ledger.WriteTx, frame seam.ConversationFrame) error {
	var result seam.Result
	if err := json.Unmarshal(frame.Payload, &result); err != nil {
		return err
	}
	if frame.SchemaVersion != seam.SchemaResult || result.OperationID != frame.OperationID || result.ConversationID != frame.ConversationID {
		return journalError(seam.CodeProtocolUnqualified, "terminal_frame_mismatch", "Terminal frame identity does not match its operation.")
	}
	var retained int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM receipts WHERE receipt_id=? AND operation_id=? AND outcome=?`, result.ReceiptID, result.OperationID, result.Outcome).Scan(&retained); err != nil {
		return err
	}
	if retained != 1 {
		return journalError(seam.CodeLedgerBusy, "terminal_receipt_missing", "The terminal receipt was not retained; the dispatch remains held for reconciliation.")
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
	inputDigest := ""
	if len(req.Result) > 0 {
		inputDigest = digestID(string(req.Result))
	}
	if err := appendTerminalResultWithFilesTx(ctx, tx, result, req.TranscriptFiles, inputDigest, req.SentKeyframe, req.HostPromptAppends); err != nil {
		return err
	}
	if req.TranscriptFiles == nil && ((req.SentKeyframe != nil && *req.SentKeyframe != "") || len(req.HostPromptAppends) > 0) {
		text := ""
		if req.SentKeyframe != nil {
			text = *req.SentKeyframe
		}
		return appendSentKeyframeTx(ctx, tx, result, text, req.HostPromptAppends)
	}
	return nil
}

func appendTerminalResultWithFilesTx(ctx context.Context, tx *ledger.WriteTx, result seam.Result, files *TranscriptFiles, inputDigest string, keyframe *string, appends []seam.HostPromptAppend) error {
	if files == nil {
		return appendTerminalResultTx(ctx, tx, result)
	}
	fullPayload, err := json.Marshal(result)
	if err != nil {
		return err
	}
	if inputDigest == "" {
		inputDigest = digestID(string(fullPayload))
	}
	ref, err := files.AppendResult(ctx, string(result.ConversationID), string(result.OperationID), int64(result.ConversationGeneration), inputDigest, fullPayload, keyframe, appends)
	if err != nil {
		return fmt.Errorf("append canonical terminal result body: %w", err)
	}
	if err := writeTranscriptRefTx(ctx, tx, string(result.ConversationID), "result", string(result.OperationID), int64(result.ConversationGeneration), ref); err != nil {
		return err
	}
	result.Response, result.WorkingTurns, result.FinalAssistantReport = nil, nil, nil
	return appendTerminalResultTx(ctx, tx, result, files)
}

func appendTerminalResultTx(ctx context.Context, tx *ledger.WriteTx, result seam.Result, fileManagers ...*TranscriptFiles) error {
	var commandJSON string
	err := tx.QueryRow(ctx, `SELECT command_json FROM dispatch_intents WHERE operation_id=?`, result.OperationID).Scan(&commandJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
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

// RecordTerminal composes non-completed result delivery with its receipt.
func (s *Store) RecordTerminal(ctx context.Context, rec seam.Receipt, result seam.Result) error {
	receiptJSON, err := json.Marshal(rec)
	if err != nil {
		return err
	}
	return recordReceiptWithResult(ctx, s.ledger, s.log, string(rec.OperationID), string(rec.ReceiptID), string(rec.Outcome), receiptJSON, string(rec.Outcome),
		RecordReceiptCoordinates{ConversationID: string(rec.Causal.ConversationID), CommandID: string(rec.CommandID), MessageID: string(rec.Causal.MessageID)},
		revisionValue(rec.ConfigRevision), &result, s.transcriptFiles)
}
