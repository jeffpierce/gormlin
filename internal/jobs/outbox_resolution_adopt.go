package jobs

import "github.com/jeffpierce/gormlin/internal/seam"

// savedResolutionOutcome is what a caller returns when the resolution that was
// actually saved is not the one it tried to save.
type savedResolutionOutcome struct {
	reply seam.HeldJobResultResolveReply
	err   error
}

// adoptSavedResolution reads the resolution saveHeldResultResolution actually
// kept. A caller that lost a concurrent race gets the winner's resolution back:
// it must never deliver with its own fresh inbox item id, or two windows (or a
// window and an agent) would each queue a wake (held_review B1). done=true
// means the caller returns outcome as is; otherwise it continues with the
// adopted resolution, whose inbox item id every racer shares.
func adoptSavedResolution(row body, command seam.HeldJobResultResolveCommand) (savedResolutionOutcome, bool, seam.JobResultResolution) {
	if row.Delivery == nil || row.Delivery.Resolution == nil {
		return savedResolutionOutcome{err: jobErr(seam.CodeJobConflict, "held job result resolution was not saved")}, true, seam.JobResultResolution{}
	}
	saved := *row.Delivery.Resolution
	if saved.State == seam.JobResultResolutionSettled {
		return savedResolutionOutcome{reply: alreadyResolvedReply(row)}, true, saved
	}
	if saved.Choice != command.Choice {
		return savedResolutionOutcome{err: resultResolutionRefusal("resolution_in_progress")}, true, saved
	}
	return savedResolutionOutcome{}, false, saved
}
