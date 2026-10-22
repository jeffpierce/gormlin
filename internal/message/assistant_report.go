package message

import "github.com/jeffpierce/gormlin/internal/seam"

func ordinaryFinalAssistantReport(working *seam.WorkingTurnSequence, start uint64) *seam.AssistantReportReference {
	if working == nil || len(working.Turns) == 0 {
		return nil
	}
	turn := working.Turns[len(working.Turns)-1]
	if turn.Sequence < start || turn.Role != seam.WorkingTurnAssistant || !hasReportContent(turn.Content) {
		return nil
	}
	sequence := turn.Sequence
	return &seam.AssistantReportReference{Kind: seam.AssistantReportWorkingTurn, WorkingTurnSequence: &sequence}
}

func completedAssistantReport(job *dispatchJob, outcome seam.DispatchOutcome) *seam.AssistantReportReference {
	var report *seam.AssistantReportReference
	if job.binding.ExecutionMode == seam.ExecutionModeNativeAgent {
		report = cloneAssistantReport(outcome.FinalAssistantReport)
	} else {
		report = cloneAssistantReport(job.finalAssistantReport)
	}
	if report == nil {
		return &seam.AssistantReportReference{Kind: seam.AssistantReportUnavailable}
	}
	return report
}

func cloneAssistantReport(report *seam.AssistantReportReference) *seam.AssistantReportReference {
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

func hasReportContent(content seam.Content) bool {
	for _, block := range content.Blocks {
		if block.Type == seam.ContentBlockText || block.Type == seam.ContentBlockImage {
			return true
		}
	}
	return false
}
