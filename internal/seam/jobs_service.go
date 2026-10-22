package seam

import "context"

type JobStatus struct {
	Job               JobRecord               `json:"job"`
	Waiter            *JobWaiter              `json:"waiter,omitempty"`
	ResultDelivery    *JobResultOutboxRecord  `json:"result_delivery,omitempty"`
	Output            *JobOutputCoverage      `json:"output,omitempty"`
	OutputUnavailable bool                    `json:"output_unavailable"`
	Actions           []JobAction             `json:"actions"`
	CanCancel         bool                    `json:"can_cancel"`
	OwnerObservation  *HostProcessObservation `json:"owner_observation,omitempty"`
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
