package seam

import "time"

// Schema names the page and host exchange for command jobs and their files.
const (
	SchemaJobsList              = "gormlin.jobs.list.v1"
	SchemaJobsStatus            = "gormlin.jobs.status.v1"
	SchemaJobsOutput            = "gormlin.jobs.output.v1"
	SchemaJobsCancel            = "gormlin.jobs.cancel.v1"
	SchemaJobsHeldResults       = "gormlin.jobs.held_results.v1"
	SchemaJobsHeldResultResolve = "gormlin.jobs.held_result.resolve.v1"
	SchemaJobsActions           = "gormlin.jobs.actions.v1"

	// The operator's add-to-goal control: the active goals it can pick from, and the tag itself.
	SchemaJobsGoalChoices = "gormlin.jobs.goal_choices.v1"
	SchemaJobsGoalTag     = "gormlin.jobs.goal_tag.v1"

	SchemaJobsArchive             = "gormlin.jobs.archive.v1"
	SchemaJobsUnarchive           = "gormlin.jobs.unarchive.v1"
	SchemaJobsDelete              = "gormlin.jobs.delete.v1"
	SchemaJobsArchived            = "gormlin.jobs.archived.v1"
	SchemaJobsArchivedPage        = "gormlin.jobs.archived.page.v1"
	SchemaJobsArchivedChildReview = "gormlin.jobs.archived.child-review.v1"
)

// JobsListRequest is the page's request for one page of command jobs. Limit is
// the page size (the host defaults and bounds it); Cursor is the job ID the
// previous page ended before. State narrows the list: empty is every job, "unfinished" (JobListUnfinished)
// is only the jobs that have not ended, however old they are.
// HeldJobResultsRequest lists unresolved results in the selected principal and owner machine.
type HeldJobResultsRequest struct{}

// HeldJobResultResolveRequest is the operator or authorized agent's one-result decision.
type HeldJobResultResolveRequest struct {
	ResultID OpaqueID                  `json:"result_id"`
	Choice   JobResultResolutionChoice `json:"choice"`
}

type JobsListRequest struct {
	Limit  int      `json:"limit"`
	Cursor OpaqueID `json:"cursor"`
	State  string   `json:"state,omitempty"`
}

// JobFileRequest names the one job file an archive, unarchive or delete acts on.
type JobFileRequest struct {
	JobID        string `json:"job_id"`
	ArchiveMonth string `json:"archive_month,omitempty"`
}

// ArchivedChildReviewReply is a principal-qualified read of one archived child.
type ArchivedChildReviewReply struct {
	Job ArchivedJob `json:"job"`
}

// ArchivedJobPageRequest is an opaque principal-bound continuation.
type ArchivedJobPageRequest struct {
	Cursor string `json:"cursor,omitempty"`
	Limit  int    `json:"limit,omitempty"`
}

// Total counts verified, orderable rows; TotalExact is false if a saved owner
// or ordering coordinate could not be qualified. Orphans are a separate view.
type ArchivedJobPage struct {
	Jobs           []ArchivedJob       `json:"jobs"`
	Total          int                 `json:"total"`
	TotalExact     bool                `json:"total_exact"`
	HasMore        bool                `json:"has_more"`
	NextCursor     string              `json:"next_cursor,omitempty"`
	CursorReset    bool                `json:"cursor_reset,omitempty"`
	OrphanSidecars []OrphanJobSidecars `json:"orphan_sidecars"`
	OrphanTotal    int                 `json:"orphan_total"`
}

// JobFileReceipt confirms an archive, unarchive or delete took effect.
type JobFileReceipt struct {
	JobID string `json:"job_id"`
}

// ArchivedJob is one row of the Archived view. Month is the month it is filed under (YYYY-MM, local time: its
// last activity, jobs/archive/<kind>/<YYYY-MM>/); the view groups by it. ArchivedAt is when it was archived,
// absent when no time was recorded.
type ArchivedJob struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Title string `json:"title"`
	State string `json:"state"`
	Cause string `json:"cause"`
	// DeliveryReview describes retained delivery uncertainty separately from the job outcome.
	DeliveryReview      string     `json:"delivery_review,omitempty"`
	CreatedAt           time.Time  `json:"created_at"`
	UpdatedAt           time.Time  `json:"updated_at"`
	OwnerConversationID string     `json:"owner_conversation_id"`
	Month               string     `json:"month"`
	ArchivedAt          *time.Time `json:"archived_at,omitempty"`
}

// ArchivedJobList is the Archived view: the newest archived jobs and the total.
// OrphanJobSidecars describes retained files whose old envelope was removed.
// It does not claim a job kind, title, owner, or successful outcome.
type OrphanJobSidecars struct {
	ID    string   `json:"id"`
	Paths []string `json:"paths"`
}

type ArchivedJobList struct {
	OrphanSidecars []OrphanJobSidecars `json:"orphan_sidecars"`
	OrphanTotal    int                 `json:"orphan_total"`
	Jobs           []ArchivedJob       `json:"jobs"`
	Total          int                 `json:"total"`
}

// JobGoalChoicesRequest asks for the active goals a running job can be added to.
type JobGoalChoicesRequest struct{}

// JobGoalChoice is one active goal in the add-to-goal picker.
type JobGoalChoice struct {
	GoalID          OpaqueID `json:"goal_id"`
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	Objective       string   `json:"objective"`
	Revision        uint64   `json:"revision"`
}

// JobGoalChoices lists the principal's active goals, newest first.
type JobGoalChoices struct {
	Goals []JobGoalChoice `json:"goals"`
}

// JobGoalTagRequest is the operator adding one running job to one goal. The
// host runs it through the same tag the agent's goal_tag tool uses.
type JobGoalTagRequest struct {
	JobID           OpaqueID `json:"job_id"`
	GoalID          OpaqueID `json:"goal_id"`
	StandingAgentID OpaqueID `json:"standing_agent_id"`
}
