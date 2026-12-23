package message

import (
	"crypto/sha256"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Freeze each event batch only once. Tool-boundary events join the tail,
// never the already-sent user message. The same appends survive policy parks
// and transcript reloads even if the authority later updates delivery facts.
func (job *dispatchJob) projectGoalControls(req *seam.DispatchRequest) {
	if job.op != nil && len(job.op.goalControlEvents) > len(req.HostGoalControlEvents) {
		req.HostGoalControlEvents = job.op.goalControlEvents
	}
	sent := seam.SentGoalControlCount(req.HostPromptAppends)
	if sent >= len(req.HostGoalControlEvents) {
		return
	}
	events := req.HostGoalControlEvents[sent:]
	job.appendGoalMetadata(req, []seam.HostPromptAppend{{Text: seam.HostGoalControlPrompt(req.Command.OperationID, events, false), GoalControlCount: len(events)}})
}

// The observation clock and live transcript cursor advance every turn
// (goalruntime.ResolveGoalTarget). Neither changes the goal. Keep their real
// values on the wire and in the operation snapshot for the original turn.
func relatedGoalAppend(refs []seam.GoalReferenceContext) seam.HostPromptAppend {
	if len(refs) == 0 {
		return seam.HostPromptAppend{}
	}
	stable := append([]seam.GoalReferenceContext(nil), refs...)
	for i := range stable {
		stable[i].ObservedAt = time.Time{}
		stable[i].CurrentTarget.HeadID = ""
		stable[i].CurrentTarget.Generation = 0
	}
	digest := sha256.Sum256([]byte(provider.RelatedGoalContextInstructions(stable)))
	return seam.HostPromptAppend{Text: "\n\n" + provider.RelatedGoalContextInstructions(refs), RelatedGoalDigest: fmt.Sprintf("%x", digest)}
}

func lastRelatedGoal(appends []seam.HostPromptAppend) string {
	for i := len(appends) - 1; i >= 0; i-- {
		if appends[i].RelatedGoalDigest != "" {
			return appends[i].RelatedGoalDigest
		}
	}
	return ""
}
