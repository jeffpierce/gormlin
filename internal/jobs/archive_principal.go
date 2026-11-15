package jobs

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ArchivePrincipal reads the original producer, never the current operator.
func ArchivePrincipal(job jobfiles.Job) (seam.OpaqueID, error) {
	b, err := decodeBody(job, seam.JobTarget{})
	if err != nil || b.Record.JobAttemptID == "" || b.Record.Producer.PrincipalID == "" {
		return "", fmt.Errorf("command job principal is unavailable")
	}
	p := b.Record.Producer
	if p.Origin != nil {
		if p.Origin.Endpoint.PrincipalID != "" && p.Origin.Endpoint.PrincipalID != p.PrincipalID {
			return "", fmt.Errorf("command job principal is inconsistent")
		}
		if p.Origin.Work != nil && p.Origin.Work.Producer.PrincipalID != "" && p.Origin.Work.Producer.PrincipalID != p.PrincipalID {
			return "", fmt.Errorf("command job principal is inconsistent")
		}
	}
	return p.PrincipalID, nil
}
