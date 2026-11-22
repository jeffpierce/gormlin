package seam

import "context"

type JobStatus struct {
	Job                           JobRecord               `json:"job"`
	Waiter                        *JobWaiter              `json:"waiter,omitempty"`
	ResultDelivery                *JobResultOutboxRecord  `json:"result_delivery,omitempty"`
	Output                        *JobOutputCoverage      `json:"output,omitempty"`
	OutputUnavailable             bool                    `json:"output_unavailable"`
	Actions                       []JobAction             `json:"actions"`
	ActionsNextCursor             string                  `json:"actions_next_cursor,omitempty"`
	ActionsError                  string                  `json:"actions_error,omitempty"`
	ActionsIncompleteReason       string                  `json:"actions_incomplete_reason,omitempty"`
	CanCancel                     bool                    `json:"can_cancel"`
	CanResolveRetainingResources  bool                    `json:"can_resolve_retaining_resources"`
	ResourceResolutionUnavailable string                  `json:"resource_resolution_unavailable,omitempty"`
	OutputError                   string                  `json:"output_error,omitempty"`
	OwnerObservation              *HostProcessObservation `json:"owner_observation,omitempty"`
	// RootExited is set only while the job runs: its root process exited and
	// the descendants it names are still alive inside the job.
	RootExited *JobRootExitNotice `json:"root_exited_descendants_running,omitempty"`
}

// CommandJobs is the one tool/operator authority. Its inputs are host-stamped;
// ingress owns live endpoint/attachment and tool-policy validation. This owner
// independently checks principal+host scope for every read or mutation.
type CommandJobs interface {
	// Start computes the replay digest from intent's requested command and
	// producer; caller-supplied digest/owner are overwritten. process is transient
	// prepared input, never JSON. A successful admission does not mean launch
	// or process completion; the returned accepted job can already be queried.
	Start(ctx context.Context, intent JobStartIntent, process JobProcessSpec) (JobAdmission, error)
	List(ctx context.Context, actor JobControlActor, query JobListQuery) (JobList, error)
	Status(ctx context.Context, actor JobControlActor, target JobTarget) (JobStatus, error)
	Output(ctx context.Context, actor JobControlActor, query JobOutputQuery) (JobOutputPage, error)
	Cancel(context.Context, JobCancelCommand) (JobCancelAdmission, error)
}
