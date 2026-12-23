package seam

import (
	"context"
	"time"
)

// WorktreeOrigin is the isolated checkout a DAG worker attempt edits in and the
// base branch its approved changeset lands on. It is the one definition shared
// by the DAG (creates it), review (lands it) and the status wire.
type WorktreeOrigin struct {
	Repo       string `json:"repo"`        // base checkout top level
	BaseRef    string `json:"base_ref"`    // base branch, e.g. refs/heads/main
	BaseCommit string `json:"base_commit"` // run base commit the branch started at
	Path       string `json:"path"`        // worktree checkout
	Branch     string `json:"branch"`      // task branch, e.g. gormlin/<run>/<task>
	// CommonDir is the repository's shared git directory; branch reads use it
	// because Repo may be a worker checkout that cleanup later removes. Empty on
	// work recorded before it existed.
	CommonDir string `json:"common_dir,omitempty"`
	// AttemptTerminal is populated only by the DAG's retained-attempt reader;
	// it lets run artifacts prefer committed branch content after task end.
	AttemptTerminal bool `json:"-"`
}

// WorktreeOffer asks review to offer a finished attempt's worktree as that
// task's one changeset.
type WorktreeOffer struct {
	Principal       OpaqueID
	RunID           OpaqueID
	TaskID          OpaqueID
	AttemptID       OpaqueID
	StandingAgentID OpaqueID
	Intent          string
	Worktree        WorktreeOrigin
}

// WorktreeOfferer is implemented by review. It returns the proposal now
// representing the attempt (an existing one if the worker already published).
// An empty ID with a nil error means the worktree has no changes to offer.
type WorktreeOfferer interface {
	OfferWorktree(context.Context, WorktreeOffer) (OpaqueID, error)
}

// WorktreeResolver is implemented by the DAG store: review asks it which
// worktree, if any, an attempt edits in.
type WorktreeResolver interface {
	WorktreeOf(runID, taskID, attemptID OpaqueID) (*WorktreeOrigin, error)
}

// DAGWorktree is an attempt's isolation as reported in status.
type DAGWorktree struct {
	Branch     string                    `json:"branch"`
	Path       string                    `json:"path"`
	State      DAGWorktreeState          `json:"state"`
	ProposalID OpaqueID                  `json:"proposal_id,omitempty"`
	Error      string                    `json:"error,omitempty"`
	Cleanup    *DAGWorktreeCleanupRecord `json:"cleanup_record,omitempty"`
}

// DAGWorkerReport is one entry a worker logged: its task_complete report, or
// a dag log_suggested note.
type DAGWorkerReport struct {
	Sequence  int                 `json:"sequence"`
	Kind      DAGWorkerReportKind `json:"kind"`
	Text      string              `json:"text"`
	CreatedAt time.Time           `json:"created_at"`
}

// DAGWorkerReports is implemented by the DAG store. The actor is the accepted
// tool caller; the report lands on that worker's current attempt.
type DAGWorkerReports interface {
	LogWorkerReport(ctx context.Context, actor LiveControlActor, kind, text string) (DAGWorkerReport, error)
}

// DAGTaskCompletion is implemented by the DAG store: the accepted worker marks
// its own current attempt finished. A second call replaces the report.
type DAGTaskCompletion interface {
	CompleteTask(ctx context.Context, actor LiveControlActor, report string) (DAGWorkerReport, error)
}
