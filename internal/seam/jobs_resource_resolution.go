package seam

import (
	"context"
	"time"
)

const SchemaJobsResolveResources = "gormlin.jobs.resolve_resources.v1"
const JobResolutionKeepResources = "interrupted_keep_resources"
const JobRetainedResourcesWarning = "Resolved as interrupted by the operator. Process-group exit remains unobserved; temporary files are retained. No processes were stopped and no files were deleted."

// JobResourceResolution is a retained job fact, not a process-exit observation
// or a durable control/replay ledger. The original owner and Exit stay intact.
type JobResourceResolution struct {
	Disposition      string                 `json:"disposition"`
	ReasonCode       string                 `json:"reason_code"`
	ResolvedAt       time.Time              `json:"resolved_at"`
	PrincipalID      OpaqueID               `json:"principal_id"`
	HostID           OpaqueID               `json:"host_id"`
	OwnerObservation HostProcessObservation `json:"owner_observation"`
}

// JobResourcesRetained also protects records without a temp directory: deleting
// them would erase the explicit unresolved process/resource warning.
func JobResourcesRetained(record JobRecord) bool {
	return record.ResourceResolution != nil
}

type JobResolveResourcesCommand struct {
	JobTarget
	ExpectedRevision int64           `json:"expected_revision"`
	Actor            JobControlActor `json:"-"`
}

// JobLegacyResourceResolver persists the operator disposition only after the
// authority has qualified exact owner death and finalized retained output.
type JobLegacyResourceResolver interface {
	ResolveLegacyResources(context.Context, JobResolveResourcesCommand, HostProcessIdentity, HostProcessObservation) (JobRecord, error)
}

// OperatorJobResourceResolver is deliberately not a new jobs-tool action.
type OperatorJobResourceResolver interface {
	ResolveResources(context.Context, JobResolveResourcesCommand) (JobAdmission, error)
}
