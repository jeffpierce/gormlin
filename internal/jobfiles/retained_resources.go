package jobfiles

import (
	"encoding/json"
	"fmt"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func refuseRetainedResources(job Job) error {
	if job.Kind != "command" {
		return nil
	}
	var body struct {
		Record seam.JobRecord `json:"record"`
	}
	if err := json.Unmarshal(job.Body, &body); err != nil {
		return fmt.Errorf("cannot qualify job %s resource retention: %w", job.ID, err)
	}
	if seam.JobResourcesRetained(body.Record) {
		return seam.TypedError{Code: seam.CodeJobDenied, Message: "job retains unresolved process resources; deleting its evidence is not permitted"}
	}
	return nil
}
