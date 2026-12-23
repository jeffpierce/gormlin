package contextplan

import "github.com/jeffpierce/gormlin/internal/seam"

// Run after source ControlLinks have been projected: their canonical block
// coordinates must not be shifted by detached lifecycle metadata.
func projectGoalControlHistory(req seam.DispatchRequest) seam.DispatchRequest {
	if len(req.HostGoalControlHistory) == 0 {
		return req
	}
	req.History.Entries = append([]seam.TranscriptEntry(nil), req.History.Entries...)
	for i := range req.History.Entries {
		entry := &req.History.Entries[i]
		events := req.HostGoalControlHistory[entry.OperationID]
		if len(events) == 0 || seam.SentGoalControlCount(entry.HostPromptAppends) > 0 {
			continue
		}
		if entry.WorkingTurns == nil {
			entry.Input = seam.WithHostGoalControl(entry.Input, entry.OperationID, events, true)
			continue
		}
		sequence := *entry.WorkingTurns
		sequence.Turns = append([]seam.WorkingTurn(nil), sequence.Turns...)
		for j := range sequence.Turns {
			if sequence.Turns[j].Role == seam.WorkingTurnUser {
				sequence.Turns[j].Content = seam.WithHostGoalControl(sequence.Turns[j].Content, entry.OperationID, events, true)
				break
			}
		}
		entry.WorkingTurns = &sequence
	}
	return req
}
