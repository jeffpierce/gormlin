package conversation

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// refuseLiveLocked records a deterministic no-effect refusal. It is only used
// before an issued effect. The caller holds f.mu.
func (s *Store) refuseLiveLocked(rec *liveRecord, reason string) error {
	command := rec.cmd
	if liveControlStateRank(command.State) >= liveControlStateRank(seam.LiveControlIssued) {
		return admissionConflict("live_control_effect", "An issued live-control action cannot be refused as no effect.")
	}
	if command.Result != nil {
		return nil
	}
	now := time.Now().UTC()
	previous := command.State
	result := seam.LiveControlResult{State: seam.LiveControlRefused, NoEffect: true, Reason: reason, Target: command.Target, FinishedAt: now}
	command.State, command.UpdatedAt, command.Result = seam.LiveControlRefused, now, &result
	rec.cmd = command
	rec.addTransition(command, previous, seam.LiveControlRefused, "refused_no_effect", &result)
	s.log.Info("conversation.live_control.refused", "module", "conversation", "command_id", command.CommandID, "from_state", previous, "reason", reason)
	return nil
}
