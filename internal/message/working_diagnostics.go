package message

import (
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// noteCommittedResult records the committed terminal journal shape on the turn
// without transcript bodies, and marks the turn's effect committed: the store
// acknowledged the commit before this is called.
func noteCommittedResult(turn *diag.Unit, result seam.Result) {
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
				for _, wt := range result.WorkingTurns.Turns {
					if wt.Sequence == reportSequence && wt.Role == seam.WorkingTurnAssistant {
						reportTurnPresent = true
						break
					}
				}
			}
		}
	}
	turn.SetEffect(seam.EffectCommitted)
	turn.Set("partial_committed", result.PartialCommitted)
	turn.Set("conversation_head_id", string(result.ConversationHeadID))
	turn.Set("conversation_generation", result.ConversationGeneration)
	turn.Set("working_present", result.WorkingTurns != nil)
	turn.Set("working_revision", revision)
	turn.Set("working_turn_count", turns)
	turn.Set("response_block_count", responseBlocks)
	turn.Set("final_report_kind", reportKind)
	turn.Set("final_report_working_reference", reportWorkingReference)
	turn.Set("final_report_working_sequence", reportSequence)
	turn.Set("final_report_working_turn_present", reportTurnPresent)
}
