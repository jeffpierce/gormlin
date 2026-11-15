package dag

import (
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func ArchivePrincipal(job jobfiles.Job) (seam.OpaqueID, error) {
	var run runDoc
	if job.Kind != kindDAG || json.Unmarshal(job.Body, &run) != nil || run.RunID == "" || string(run.RunID) != job.ID || run.Principal == "" {
		return "", fmt.Errorf("run principal is unavailable")
	}
	if run.Endpoint.PrincipalID != "" && string(run.Endpoint.PrincipalID) != run.Principal {
		return "", fmt.Errorf("run principal is inconsistent")
	}
	return seam.OpaqueID(run.Principal), nil
}
