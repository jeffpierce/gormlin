package conversation

import (
	"context"
	"time"
)

// SettleInterruptedDispatches is the boot-time chat sweep. Operations live in
// process only, so a restart leaves none active, except those an open policy
// hold keeps: boot first rebuilds the holds recorded on the transcripts
// (policy_hold_rebuild.go) and leaves their operations alone. A turn whose
// admission line has no result line and no committed message was otherwise
// cut off by the previous process and is closed with an interrupted result
// line. A paused hold that could not be continued is closed by the rebuild,
// with its own interrupted result naming the stop. The
// sweep runs once per process: the recovery observer calls it repeatedly, and
// a turn admitted by this process after boot must not be mistaken for an
// earlier one.
func (s *Store) SettleInterruptedDispatches(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s.admissionSweepDone.Load() {
		return nil
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return err
	}
	started := time.Now()
	err = s.rebuildPolicyHolds(ctx, files)
	if err != nil {
		return err
	}
	settled, failed, err := files.SettleUnfinishedAdmissions(ctx, func(operationID string) bool {
		if _, ok := dispatchIntentFor(operationID); ok {
			return true
		}
		return s.holdKeepsOperation(operationID)
	})
	if err != nil {
		return err
	}
	s.admissionSweepDone.Store(true)
	files.notePass("interrupted_turns", started, 0)
	s.log.Info("conversation receipt", "module", "conversation", "receipt", true, "stage", "interrupted-turns-settled",
		"settled", settled, "failed_transcripts", failed, "outcome", "interrupted")
	return nil
}
