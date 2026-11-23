package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// goalChildInvocation resolves only the accepted invocation whose host-stamped
// origin matches the durable child admission. Later conversation turns are
// independent operations, not substitutes for that invocation.
func (f *TranscriptFiles) goalChildInvocation(ctx context.Context, child seam.ChildAdmission) (seam.OpaqueID, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	defer f.lockConv(string(child.Child.ConversationID), "goal_child_invocation")()
	_, path, transcriptID, err := f.state(string(child.Child.ConversationID))
	if err != nil {
		return "", err
	}
	state, err := readTranscriptFile(path, string(child.Child.ConversationID), transcriptID, true)
	if err != nil {
		return "", err
	}
	var found seam.OpaqueID
	rootFound := false
	for _, line := range state.ordered {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		if line.Kind == factKinds && line.Fact == factRoot {
			var root ConversationRoot
			if rootFound || json.Unmarshal(line.Value, &root) != nil || root.AdmissionCoverageVersion != 1 || root.StandingAgentID != string(child.Child.StandingAgentID) {
				return "", producerUnavailable("goal_child_admission_coverage_unavailable")
			}
			rootFound = true
		}
		if line.Kind != "admission" {
			continue
		}
		if !rootFound {
			return "", producerUnavailable("goal_child_admission_coverage_unavailable")
		}
		if line.Origin == nil || (line.Origin.Kind == "work" && (line.Origin.Work == nil || line.Origin.Work.WorkOriginID == "")) {
			return "", producerUnavailable("goal_child_admission_origin_unavailable")
		}
		if line.Origin.Work == nil || line.Origin.Work.WorkOriginID != child.WorkOriginID {
			continue
		}
		origin, work := line.Origin, line.Origin.Work
		var accepted seam.Accepted
		if json.Unmarshal(line.Accepted, &accepted) != nil || origin.Kind != "work" ||
			origin.ConversationID != child.Child.ConversationID || work.OriginKind != "child" ||
			work.OriginOperationID != child.OperationID || work.InvocationID == "" || work.Producer != child.Producer ||
			accepted.OperationID == "" || string(accepted.OperationID) != line.OperationID ||
			accepted.State != seam.AcceptanceAccepted || accepted.ConversationID != child.Child.ConversationID || accepted.StandingAgentID != child.Child.StandingAgentID {
			return "", producerUnavailable("goal_child_invocation_lineage")
		}
		// The versioned root proves all admissions since conversation creation
		// are retained in append order. Later work-origin invocations are not
		// the initial invocation, even if their timestamps move backwards.
		if found == "" {
			found = accepted.OperationID
		}
	}
	if !rootFound || found == "" {
		return "", producerUnavailable("goal_child_invocation_not_retained")
	}
	return found, nil
}
