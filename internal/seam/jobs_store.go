package seam

import "context"

type JobAdmission struct {
	Job JobRecord `json:"job"`
}

type JobCancelAdmission struct {
	Job    JobRecord `json:"job"`
	Action JobAction `json:"action"`
	// Disposition says what this stop found: JobCancelStopping (it began the
	// stop), JobCancelAlreadyStopping (an earlier stop was under way) or
	// JobCancelAlreadyEnded (the job had finished). Every one is a success.
	// JobCancelStopFailed: the stop was tried first, but its terminate request
	// failed and nothing confirms the job is stopping; pressing Stop again
	// tries again.
	Disposition string `json:"disposition,omitempty"`
	// Replayed is read by jobcontrol.Authority.Cancel to skip a second cancel execution; never on the wire.
	Replayed bool `json:"-"`
}

const (
	JobCancelStopping        = "stopping"
	JobCancelAlreadyStopping = "already_stopping"
	JobCancelAlreadyEnded    = "already_ended"
	JobCancelStopFailed      = "stop_failed"
)

type JobListQuery struct {
	PrincipalID    OpaqueID
	HostID         OpaqueID // Exact producer-host scope, mutually exclusive with OwnerMachineID.
	OwnerMachineID string   // Host-qualified cold-read scope; never page/tool authority.
	BeforeJobID    OpaqueID
	Limit          int // Default 50, maximum 100; IDs are pagination keys, not time.
	// State is empty (every job) or JobListUnfinished (only jobs that have not ended; the archive is not read).
	State string
}

// JobListUnfinished asks a job list for only the jobs that have not ended.
const JobListUnfinished = "unfinished"

type JobList struct {
	Jobs       []JobRecord `json:"jobs"`
	NextCursor OpaqueID    `json:"next_cursor,omitempty"`
}

// JobSettlement carries actual observation, not a verdict inferred from an OS
// request acknowledgement. ReasonCode is a bounded registered cause, never a
// raw command, environment, arbitrary process output or raw OS error string.
type JobSettlement struct {
	Outcome                    JobOutcome
	ReasonCode                 string
	NoProcessCreated           bool
	ExternalOutcomeUnconfirmed bool
	// Cause is bounded failure text, including partial-creation setup failure; it never
	// carries environment values or command output.
	Cause string
	Exit  *JobProcessExit
}

// JobCleanupRecorder retains observed process evidence while cleanup remains
// pending. It never marks a job terminal or invents an exit from a kill request.
type JobCleanupRecorder interface {
	RecordCleanup(context.Context, JobTarget, HostProcessIdentity, *HostProcessIdentity, JobSettlement) (JobRecord, error)
}

// JobRepository owns the lifecycle of command jobs: one file per job
// (jobs/<job_id>.json) plus in-process control state. OS creation, termination
// and output waits never occur inside a method. Every mutation checks the
// exact target and owner. Identity and JSON types live here; the files live
// only in internal/jobs.
type JobRepository interface {
	// Admit first checks principal+operation+tool-call exact replay, then bounds.
	// It mints job/attempt/receipt identities once. Changed digest/provenance
	// under the same replay key is a conflict, never another process.
	Admit(context.Context, JobStartIntent) (JobAdmission, error)
	Get(context.Context, JobTarget) (JobRecord, error)
	List(context.Context, JobListQuery) (JobList, error)
	// BeginLaunch atomically claims accepted -> starting unless cancelled.
	// Its caller owns the in-memory launch slot; a repeat is NOT launch authority.
	BeginLaunch(ctx context.Context, target JobTarget, owner HostProcessIdentity) (JobRecord, error)
	// MarkRunning retains the exact incarnation even if cancel was admitted
	// during launch; the control worker then targets this owned live handle.
	MarkRunning(ctx context.Context, target JobTarget, owner, root HostProcessIdentity) (JobRecord, error)
	// Settle is immutable/idempotent for identical terminal evidence. Success
	// requires root exit zero + group empty + no cancel/shutdown intent. Failed
	// without exit needs NoProcessCreated. Interrupted preserves uncertainty.
	Settle(ctx context.Context, target JobTarget, owner HostProcessIdentity, evidence JobSettlement) (JobRecord, error)
	// AdmitCancel validates the actor's principal/host and resolves the job by
	// JobID (the current attempt). Exact replay of a command id returns the first
	// receipt. The owner normally requests termination first. With a full live
	// index it needs a fresh admission before acting, so refuse an uncertain
	// identity before recording intent on an active job.
	AdmitCancel(context.Context, JobCancelCommand) (JobCancelAdmission, error)
	// SetAction advances separate observable control progress; it cannot rewrite
	// receipt identity or terminal job evidence. Repeating the same state is safe.
	SetAction(ctx context.Context, target JobTarget, commandID OpaqueID, owner HostProcessIdentity, state JobActionState, reason string) (JobAction, error)
	Actions(context.Context, JobTarget) ([]JobAction, error)
	// MarkShutdown records host intent before kill-on-close. No exit is inferred.
	MarkShutdown(ctx context.Context, target JobTarget, owner HostProcessIdentity) (JobRecord, error)
	// Active returns accepted/starting/running records for recovery. The caller
	// must qualify an old owner's death before resolving its jobs as interrupted.
	// It must never launch an accepted intent recovered after host restart.
	Active(context.Context) ([]JobRecord, error)
}
