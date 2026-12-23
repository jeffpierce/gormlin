package message

import (
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// appendRelatedGoalPrompt keeps the timestamped, read-only observation out of
// the provider's stable system prefix. The current keyframe is turn-local;
// policy restore appends after the current working tail without rewriting the
// already-sent keyframe. RelatedGoalContext remains on opState as the accepted
// snapshot and only this detached provider request is cleared.
func appendRelatedGoalPrompt(job *dispatchJob, req *seam.DispatchRequest) {
	if req == nil {
		return
	}
	// Ordinary replay compares only against the suffix that survived compaction.
	// The operation owns the snapshot until projectGoalPrompt runs.
	if req.Binding.ExecutionMode == seam.ExecutionModeOrdinary && job != nil && job.op != nil {
		req.RelatedGoalContext = nil
		return
	}
	text := provider.RelatedGoalContextInstructions(req.RelatedGoalContext)
	req.RelatedGoalContext = nil
	if text == "" {
		return
	}
	addition := "\n\n" + text
	if job != nil && job.keyframe != nil && job.keyframe.sent {
		if job.keyframe.relatedGoalContextAppended {
			req.HostPromptAppends = cloneHostPromptAppends(job.keyframe.appends)
			return
		}
		for _, existing := range job.keyframe.appends {
			if existing.Text == addition {
				job.keyframe.relatedGoalContextAppended = true
				req.HostPromptAppends = cloneHostPromptAppends(job.keyframe.appends)
				return
			}
		}
	}
	if job != nil {
		job.appendHarnessContext(req, addition)
		if job.keyframe != nil {
			job.keyframe.relatedGoalContextAppended = true
		}
		return
	}
	req.Keyframe += addition
}
