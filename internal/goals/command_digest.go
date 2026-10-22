package goals

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Command identity covers the requested change and host principal, not newer
// observations made while retrying it. The original receipt keeps that first
// accepted revision, ingress and cancellation scope as immutable provenance.
func goalCommandDigest(command seam.GoalCommand, caller seam.GoalCommandContext) (string, error) {
	command.GoalRevision = 0
	if command.Spec != nil {
		spec := *command.Spec
		normalizeSpecTarget(&spec, caller.PrincipalID)
		spec.Target.Original.HeadID = ""
		spec.Target.Original.Generation = 0
		spec.Target.Current = spec.Target.Original
		command.Spec = &spec
	}
	if command.Progress != nil {
		progress := *command.Progress
		progress.ReportedAt = time.Time{}
		command.Progress = &progress
	}
	payload, err := json.Marshal(struct {
		Command   seam.GoalCommand `json:"command"`
		Principal seam.OpaqueID    `json:"principal"`
		Actor     seam.GoalActor   `json:"actor"`
	}{command, caller.PrincipalID, caller.Actor})
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:]), nil
}

func normalizeSpecContent(spec *seam.GoalSpec) {
	if spec.CompletionCriteria == nil {
		spec.CompletionCriteria = []string{}
	}
	if spec.Constraints == nil {
		spec.Constraints = []string{}
	}
	if spec.Permissions == nil {
		spec.Permissions = []string{}
	}
}
