package goals

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func ArchivePrincipal(job jobfiles.Job) (seam.OpaqueID, error) {
	if job.Kind != KindGoal || job.ID == "" {
		return "", fmt.Errorf("goal identity is unavailable")
	}
	g, err := decodeGoal(job)
	if err != nil || g.body.PrincipalID == "" {
		return "", fmt.Errorf("goal principal is unavailable")
	}
	if g.body.Spec.Target.PrincipalID != "" && g.body.Spec.Target.PrincipalID != g.body.PrincipalID {
		return "", fmt.Errorf("goal principal is inconsistent")
	}
	if job.Owner.ConversationID != "" && job.Owner.ConversationID != string(g.body.Original.ConversationID) {
		return "", fmt.Errorf("goal owner is inconsistent")
	}
	if job.Owner.StandingAgentID != "" && job.Owner.StandingAgentID != string(g.body.StandingAgentID) {
		return "", fmt.Errorf("goal owner is inconsistent")
	}
	return g.body.PrincipalID, nil
}
