package message

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The terminal journal shape is observable without logging transcript bodies.
func logCommittedResult(log *slog.Logger, result seam.Result) {
	var revision, reportSequence uint64
	turns, responseBlocks := 0, 0
	if result.WorkingTurns != nil {
		revision, turns = result.WorkingTurns.Revision, len(result.WorkingTurns.Turns)
	}
	if result.Response != nil {
		responseBlocks = len(result.Response.Blocks)
	}
	reportKind := ""
	reportWorkingReference, reportTurnPresent := false, false
	if report := result.FinalAssistantReport; report != nil {
		reportKind = string(report.Kind)
		if report.Kind == seam.AssistantReportWorkingTurn && report.WorkingTurnSequence != nil {
			reportWorkingReference, reportSequence = true, *report.WorkingTurnSequence
			if result.WorkingTurns != nil {
				for _, turn := range result.WorkingTurns.Turns {
					if turn.Sequence == reportSequence && turn.Role == seam.WorkingTurnAssistant {
						reportTurnPresent = true
						break
					}
				}
			}
		}
	}
	log.Info("message: committed", "decision_point", "commit", "receipt", true,
		"conversation_head_id", result.ConversationHeadID, "conversation_generation", result.ConversationGeneration,
		"working_present", result.WorkingTurns != nil, "working_revision", revision, "working_turn_count", turns,
		"response_block_count", responseBlocks, "final_report_kind", reportKind,
		"final_report_working_reference", reportWorkingReference, "final_report_working_sequence", reportSequence,
		"final_report_working_turn_present", reportTurnPresent)
}
