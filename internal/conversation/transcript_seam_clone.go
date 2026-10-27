package conversation

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// summarizedWorkingTurns returns a deep copy of a message's working turns with
// tool summaries filled in. The input is never written: Message.WorkingTurns
// points into the transcript file cache, whose canonical lines are re-marshaled
// to verify their SQL-side digest. Enriching that shared value in place made
// every later read of the entry fail with "digest mismatch" (rc.2 witness,
// 2026-10-22). If the copy can't be made, the turns are returned unenriched.
func summarizedWorkingTurns(in *seam.WorkingTurnSequence) *seam.WorkingTurnSequence {
	if in == nil {
		return nil
	}
	data, err := json.Marshal(in)
	if err != nil {
		return in
	}
	var out seam.WorkingTurnSequence
	if err := json.Unmarshal(data, &out); err != nil {
		return in
	}
	for i := range out.Turns {
		tools.AddToolSummaries(&out.Turns[i].Content)
	}
	return &out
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
