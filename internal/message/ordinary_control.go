package message

import (
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Ordinary request lifetime spans tool redispatches. Pending input itself is
// owned only by the durable conversation inbox, never a second local queue.
type ordinaryControlState struct {
	phase                   string
	providerAttemptFinished bool
	stopRequested           bool
	terminal                bool
}

func newOrdinaryControlState() *ordinaryControlState {
	return &ordinaryControlState{phase: "provider_request"}
}
func (s *ordinaryControlState) hostSnapshot() seam.LiveHostState {
	return seam.LiveHostState{Phase: s.phase, CanQueueSteer: !s.terminal, ProviderAttemptFinished: s.providerAttemptFinished}
}

func cloneWorkingTurns(sequence *seam.WorkingTurnSequence) *seam.WorkingTurnSequence {
	if sequence == nil {
		return nil
	}
	raw, err := json.Marshal(sequence)
	if err != nil {
		return &seam.WorkingTurnSequence{Revision: sequence.Revision, Turns: append([]seam.WorkingTurn(nil), sequence.Turns...)}
	}
	var copy seam.WorkingTurnSequence
	if json.Unmarshal(raw, &copy) != nil {
		return &seam.WorkingTurnSequence{Revision: sequence.Revision, Turns: append([]seam.WorkingTurn(nil), sequence.Turns...)}
	}
	return &copy
}
