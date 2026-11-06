package seam

import "time"

// Schema names the page and host exchange for command jobs and their files.
const (
	SchemaJobsList   = "gormlin.jobs.list.v1"
	SchemaJobsStatus = "gormlin.jobs.status.v1"
	SchemaJobsOutput = "gormlin.jobs.output.v1"
	SchemaJobsCancel = "gormlin.jobs.cancel.v1"

	// The operator's add-to-goal control: the active goals it can pick from, and the tag itself.
	SchemaJobsGoalChoices = "gormlin.jobs.goal_choices.v1"
	SchemaJobsGoalTag     = "gormlin.jobs.goal_tag.v1"

	SchemaJobsArchive   = "gormlin.jobs.archive.v1"
	SchemaJobsUnarchive = "gormlin.jobs.unarchive.v1"
	SchemaJobsDelete    = "gormlin.jobs.delete.v1"
	SchemaJobsArchived  = "gormlin.jobs.archived.v1"
)

// JobsListRequest is the page's request for one page of command jobs. Limit is
// the page size (the host defaults and bounds it); Cursor is the job ID the
// previous page ended before.
type JobsListRequest struct {
	Limit  int      `json:"limit"`
	Cursor OpaqueID `json:"cursor"`
}

// JobFileRequest names the one job file an archive, unarchive or delete acts on.
type JobFileRequest struct {
	JobID string `json:"job_id"`
}

// JobFileReceipt confirms an archive, unarchive or delete took effect.
type JobFileReceipt struct {
	JobID string `json:"job_id"`
}

// ArchivedJob is one row of the Archived view.
type ArchivedJob struct {
	ID                  string    `json:"id"`
	Kind                string    `json:"kind"`
	Title               string    `json:"title"`
	State               string    `json:"state"`
	Cause               string    `json:"cause"`
	CreatedAt           time.Time `json:"created_at"`
	UpdatedAt           time.Time `json:"updated_at"`
	OwnerConversationID string    `json:"owner_conversation_id"`
}

// ArchivedJobList is the Archived view: the newest archived jobs and the total.
type ArchivedJobList struct {
	Jobs  []ArchivedJob `json:"jobs"`
	Total int           `json:"total"`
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
