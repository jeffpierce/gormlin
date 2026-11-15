package jobs

import "github.com/jeffpierce/gormlin/internal/seam"

// actionIdentityUncertainties is called with the jobs mutex held. The target
// owner has already qualified the exact command locally; these qualifiers do
// not change the saved control or imply that its effect failed.
func (s *Store) actionIdentityUncertainties(target seam.JobTarget, global globalIdentityObservation) ([]string, error) {
	uncertainTarget, err := s.actionTargetIdentityUncertain(target)
	if err != nil {
		return nil, err
	}
	var result []string
	if uncertainTarget {
		result = append(result, seam.JobReplayPriorTargetUnknown)
	}
	if global == globalIdentityUnknown {
		result = append(result, seam.JobReplayPriorGlobalUnknown)
	}
	return result, nil
}

// observeActionReplay retains the original receipt. If a different retained
// job later establishes a conflicting use of the same key, publish that fact
// alongside the original qualified receipt, without issuing the effect again.
// The jobs mutex is held by the caller.
func (s *Store) observeActionReplay(target seam.JobTarget, action seam.JobAction, global globalIdentityObservation) seam.JobAction {
	observation := action.ReplayIdentityObservation
	targetUnknown, err := s.actionTargetIdentityUncertain(target)
	if err != nil {
		targetUnknown = true
		cause := err.Error()
		s.afterMutation(func() {
			s.log.Warn("job action target replay identity unavailable", "module", "jobs", "job_id", target.JobID, "cause", cause)
		})
	}
	targetUnknown = targetUnknown || observation == seam.JobReplayPriorTargetUnknown || observation == seam.JobReplayPriorTargetAndGlobalUnknown
	globalUnknown := global == globalIdentityUnknown || observation == seam.JobReplayPriorGlobalUnknown || observation == seam.JobReplayPriorTargetAndGlobalUnknown
	if global == globalIdentityConflict || observation == seam.JobReplayPriorConflict {
		observation = seam.JobReplayPriorConflict
	} else if targetUnknown && globalUnknown {
		observation = seam.JobReplayPriorTargetAndGlobalUnknown
	} else if targetUnknown {
		observation = seam.JobReplayPriorTargetUnknown
	} else if globalUnknown {
		observation = seam.JobReplayPriorGlobalUnknown
	}
	if observation == "" || action.ReplayIdentityObservation == seam.JobReplayPriorConflict || action.ReplayIdentityObservation == observation {
		return action
	}
	action.ReplayIdentityObservation = observation
	if err := s.appendAction(target, "progress", action); err != nil {
		cause := err.Error()
		s.afterMutation(func() {
			s.log.Warn("job action replay identity observation not saved", "module", "jobs", "receipt", true,
				"job_id", target.JobID, "command_id", action.Receipt.CommandID, "observation", observation,
				"cause", cause, "effect", "original action receipt retained; this reply carries the observation")
		})
	} else {
		s.afterMutation(func() { s.jobs.SidecarChanged(Kind) })
	}
	return action
}
