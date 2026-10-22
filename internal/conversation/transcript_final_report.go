package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func attachTranscriptFinalReportsTx(ctx context.Context, tx *ledger.ReadTx, conversationID string, messages []Message) error {
	userIDs := make(map[int64]string)
	for _, message := range messages {
		if message.Role == "user" {
			userIDs[message.Generation] = message.MessageID
		}
	}
	for index := range messages {
		message := &messages[index]
		if message.Role != "assistant" || message.OperationID == "" || message.Outcome != seam.OutcomeCompleted {
			continue
		}
		var schema, payload string
		err := tx.QueryRow(ctx, `SELECT schema_version,payload_json FROM conversation_frames
			WHERE operation_id=? AND event_key='result'`, message.OperationID).Scan(&schema, &payload)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return err
		}
		if len(payload) > maxJournalPayload || schema != seam.SchemaResult {
			continue
		}
		var result seam.Result
		if json.Unmarshal([]byte(payload), &result) != nil || result.SchemaVersion != seam.SchemaResult ||
			result.OperationID != seam.OpaqueID(message.OperationID) || result.ConversationID != seam.OpaqueID(conversationID) ||
			result.Outcome != seam.OutcomeCompleted || result.ConversationGeneration != int(message.Generation) ||
			result.MessageID == "" || userIDs[message.Generation] != string(result.MessageID) || !validAssistantReport(result.FinalAssistantReport) {
			continue
		}
		message.FinalAssistantReport = cloneAssistantReportReference(result.FinalAssistantReport)
	}
	return nil
}

func validAssistantReport(report *seam.AssistantReportReference) bool {
	if report == nil {
		return false
	}
	switch report.Kind {
	case seam.AssistantReportUnavailable:
		return report.WorkingTurnSequence == nil && len(report.ProviderItemIDs) == 0
	case seam.AssistantReportWorkingTurn:
		return report.WorkingTurnSequence != nil && len(report.ProviderItemIDs) == 0
	case seam.AssistantReportProviderItems:
		if report.WorkingTurnSequence != nil || len(report.ProviderItemIDs) == 0 {
			return false
		}
		for _, id := range report.ProviderItemIDs {
			if id == "" {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func cloneAssistantReportReference(report *seam.AssistantReportReference) *seam.AssistantReportReference {
	if report == nil {
		return nil
	}
	copy := *report
	if report.WorkingTurnSequence != nil {
		sequence := *report.WorkingTurnSequence
		copy.WorkingTurnSequence = &sequence
	}
	copy.ProviderItemIDs = append([]string(nil), report.ProviderItemIDs...)
	return &copy
}
