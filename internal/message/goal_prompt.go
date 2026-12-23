package message

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const goalHeader = "\n\n[GORMLIN_HOST_GOAL "
const goalEnded = "\n\n[GORMLIN_HOST_GOAL] The previous goal no longer applies."

// Only entire host appends qualify. Never interpret quoted user, Palace,
// summary or tool text as the last accepted policy.
func lastGoalAppend(appends []seam.HostPromptAppend) string {
	for i := len(appends) - 1; i >= 0; i-- {
		text := appends[i].Text
		if text == goalEnded || strings.HasPrefix(text, goalHeader) {
			return text
		}
	}
	return ""
}

// Choose against the actual suffix left by this checkpoint. Keep the goal
// in its own host append so no parsing of the rendered keyframe is needed.
func (job *dispatchJob) projectGoalPrompt(req *seam.DispatchRequest) {
	job.preserveSentHarnessKeyframe(req)
	if req.Binding.ExecutionMode != seam.ExecutionModeOrdinary || req.Purpose != "" {
		return
	}
	// A working sequence renders each append as a message. Keep the new
	// control on the newest message, after any change to goal policy.
	defer job.projectGoalControls(req)
	if lastGoalAppend(req.HostPromptAppends) != "" || lastRelatedGoal(req.HostPromptAppends) != "" {
		return
	}
	var previous, related string
	for i := len(req.History.Entries) - 1; i >= 0 && previous == "" && related == ""; i-- {
		appends := req.History.Entries[i].HostPromptAppends
		previous, related = lastGoalAppend(appends), lastRelatedGoal(appends)
	}
	active := previous != "" && previous != goalEnded
	var additions []seam.HostPromptAppend
	if req.GoalInstructions != "" {
		var id seam.OpaqueID
		if job.op != nil && job.op.goalExecution != nil {
			id = job.op.goalExecution.GoalID
		}
		header := goalHeader + string(id) + "]\n"
		text := header + req.GoalInstructions
		if text == previous {
			return
		}
		if active && !strings.HasPrefix(previous, header) {
			additions = append(additions, seam.HostPromptAppend{Text: goalEnded})
		}
		additions = append(additions, seam.HostPromptAppend{Text: text})
	} else {
		var reference seam.HostPromptAppend
		if job.op != nil && (job.keyframe == nil || !job.keyframe.relatedGoalContextAppended) {
			reference = relatedGoalAppend(job.op.relatedGoalContext)
		}
		if active || (related != "" && reference.Text == "") {
			additions = append(additions, seam.HostPromptAppend{Text: goalEnded})
		}
		if reference.Text != "" && reference.RelatedGoalDigest != related {
			additions = append(additions, reference)
		}
	}
	job.appendGoalMetadata(req, additions)
}

func (job *dispatchJob) appendGoalMetadata(req *seam.DispatchRequest, additions []seam.HostPromptAppend) {
	if len(additions) == 0 {
		return
	}
	// If compaction removed the prior block mid-loop, follow the working
	// tail rather than changing an already-sent prefix.
	if job.keyframe != nil && job.keyframe.sent && req.WorkingTurns != nil && len(req.WorkingTurns.Turns) > 0 {
		for i := range additions {
			additions[i].AfterSequence = req.WorkingTurns.Turns[len(req.WorkingTurns.Turns)-1].Sequence
		}
	}
	req.HostPromptAppends = append(cloneHostPromptAppends(req.HostPromptAppends), additions...)
}

func goalPromptLocation(req seam.DispatchRequest) string {
	if req.Binding.ExecutionMode == seam.ExecutionModeNativeAgent {
		return "native"
	}
	switch lastGoalAppend(req.HostPromptAppends) {
	case goalEnded:
		return "ended"
	case "":
		if req.GoalInstructions == "" {
			return "none"
		}
		return "retained"
	default:
		return "turn"
	}
}
