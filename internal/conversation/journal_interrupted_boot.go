package conversation

import (
	"context"
	"time"
)

// SettleInterruptedDispatches is the boot-time policy hold pass. Operations
// live in process only, so a restart leaves none active: boot closes the holds
// recorded on the transcripts (policy_hold_rebuild.go), each held turn with an
// interrupted result naming the stop. Any other turn the previous process cut
// off (an admission line with no result line) gets no line at boot: the
// readers treat it as interrupted (interrupted_result.go). The pass runs once
// per process: the recovery observer calls it repeatedly.
func (s *Store) SettleInterruptedDispatches(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.holdRebuildDone.Load() {
		return nil
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	started := time.Now()
	if err = s.rebuildPolicyHolds(ctx, files); err != nil {
		return err
	}
	s.holdRebuildDone.Store(true)
	files.notePass("interrupted_turns", started, 0)
	s.log.Info("conversation receipt", "module", "conversation", "receipt", true, "stage", "policy-holds-settled",
		"elapsed_ms", time.Since(started).Milliseconds())
	return nil
}
