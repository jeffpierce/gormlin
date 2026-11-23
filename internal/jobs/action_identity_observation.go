package jobs

import "github.com/jeffpierce/gormlin/internal/seam"

// actionIdentityUncertainties is called with the jobs mutex held. When the
// target's own retained history has damaged evidence, the saved control says
// so; it does not change the control or imply that its effect failed. Other
// jobs' files are never read: a command id is minted per call.
func (s *Store) actionIdentityUncertainties(target seam.JobTarget) ([]string, error) {
	uncertainTarget, err := s.actionTargetIdentityUncertain(target)
	if err != nil {
		return nil, err
	}
	if uncertainTarget {
		return []string{seam.JobReplayPriorTargetUnknown}, nil
	}
	return nil, nil
}

// observeActionReplay retains the original receipt. If the target's own history
// is damaged, publish that fact alongside the original receipt, without issuing
// the effect again. The jobs mutex is held by the caller.
func (s *Store) observeActionReplay(target seam.JobTarget, action seam.JobAction) seam.JobAction {
	observation := action.ReplayIdentityObservation
	targetUnknown, err := s.actionTargetIdentityUncertain(target)
	if err != nil {
		targetUnknown = true
		cause := err.Error()
		s.afterMutation(func() {
			s.log.Warn("job action target replay identity unavailable", "module", "jobs", "job_id", target.JobID, "cause", cause)
		})
	}
	if targetUnknown && observation == "" {
		observation = seam.JobReplayPriorTargetUnknown
	} else if targetUnknown && observation == seam.JobReplayPriorGlobalUnknown {
		observation = seam.JobReplayPriorTargetAndGlobalUnknown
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
