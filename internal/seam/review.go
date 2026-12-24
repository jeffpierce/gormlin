package seam

import (
	"context"
	"time"
)

const SchemaReviewQuery = "gormlin.review.query.v1"
const SchemaReviewCommand = "gormlin.review.command.v1"

type ReviewCommand struct {
	CommandID  OpaqueID            `json:"command_id"`
	ProposalID OpaqueID            `json:"proposal_id"`
	Revision   int64               `json:"revision"`
	Digest     string              `json:"digest"`
	Action     ReviewCommandAction `json:"action"`
	Feedback   string              `json:"feedback,omitempty"`
	Path       string              `json:"path,omitempty"`
	LocationID string              `json:"location_id,omitempty"`
	// Reason is the operator's optional note on a "reject" action.
	Reason string `json:"reason,omitempty"`
}
type ReviewActionReceipt struct {
	RepositoryResults []ReviewRepositoryResult `json:"repository_results,omitempty"`
	Feedback          *ReviewFeedbackReceipt   `json:"feedback,omitempty"`
	TaskID            OpaqueID                 `json:"task_id"`
	CommandID         OpaqueID                 `json:"command_id"`
	ProposalID        OpaqueID                 `json:"proposal_id"`
	Action            ReviewCommandAction      `json:"action"`
	State             ReviewActionState        `json:"state"`
	Commit            string                   `json:"commit,omitempty"`
	Error             string                   `json:"error,omitempty"`
}
type ReviewFeedbackReceipt struct {
	WorkOriginID        OpaqueID            `json:"work_origin_id"`
	OperationID         OpaqueID            `json:"operation_id"`
	ReceiptID           OpaqueID            `json:"receipt_id"`
	WakeSequence        int64               `json:"wake_sequence"`
	EnrollmentSequence  int64               `json:"enrollment_sequence"`
	ProviderOperationID OpaqueID            `json:"provider_operation_id,omitempty"`
	ExecutionState      string              `json:"execution_state,omitempty"`
	ExecutionStage      ReviewFeedbackStage `json:"execution_stage,omitempty"`
	ExecutionDetail     string              `json:"execution_detail,omitempty"`
	ExecutionCode       string              `json:"execution_code,omitempty"`
	DecisionID          OpaqueID            `json:"decision_id,omitempty"`
	OutcomeReceiptID    OpaqueID            `json:"outcome_receipt_id,omitempty"`
}
type ReviewControl interface {
	ReviewReader
	Command(context.Context, SurfaceEndpoint, ReviewCommand) (ReviewActionReceipt, error)
}

type ReviewQuery struct {
	Action     ReviewQueryAction `json:"action"`
	Cursor     string            `json:"cursor,omitempty"`
	RunID      OpaqueID          `json:"run_id,omitempty"`
	ProposalID OpaqueID          `json:"proposal_id,omitempty"`
	Path       string            `json:"path,omitempty"`
	LocationID string            `json:"location_id,omitempty"`
	// Offset and Limit page a file read's diff rows: Offset is the first row,
	// Limit the most rows (0 means a full page). Other actions ignore them.
	Offset int `json:"offset,omitempty"`
	Limit  int `json:"limit,omitempty"`
	// Digest pins a file read to the snapshot the reader holds: when the
	// proposal's snapshot digest differs, the read is refused as stale
	// (ERR-REVIEW-DIFF-STALE). Empty reads whatever the proposal holds now.
	Digest string `json:"digest,omitempty"`
}
type ReviewFile struct {
	Sources      []RunReviewSourceReference `json:"sources,omitempty"`
	Path         string                     `json:"path"`
	Disposition  ReviewDisposition          `json:"disposition"`
	BeforeSHA256 string                     `json:"before_sha256"`
	AfterSHA256  string                     `json:"after_sha256"`
	BeforeMode   string                     `json:"before_mode"`
	AfterMode    string                     `json:"after_mode"`
	Binary       bool                       `json:"binary"`
	// TooLarge is a file whose lines are not shown because of its size. Size,
	// in bytes, is set for it and for a binary file.
	TooLarge bool  `json:"too_large,omitempty"`
	Size     int64 `json:"size,omitempty"`
	Added    int   `json:"added"`
	Removed  int   `json:"removed"`
}
type ReviewProposal struct {
	SupersedesProposalID OpaqueID `json:"supersedes_proposal_id,omitempty"`
	ID                   OpaqueID `json:"proposal_id"`
	// RunID is what the change is listed and pushed under. A change proposed
	// from a conversation and a shown commit range have no DAG run and no task;
	// theirs is an id of their own.
	RunID              OpaqueID                  `json:"run_id"`
	TaskID             OpaqueID                  `json:"task_id,omitempty"`
	AttemptID          OpaqueID                  `json:"attempt_id,omitempty"`
	StandingAgentID    OpaqueID                  `json:"standing_agent_id,omitempty"`
	Origin             *ReviewOrigin             `json:"origin,omitempty"`
	RepositoryCaptures []ReviewRepositoryCapture `json:"repository_captures,omitempty"`
	// AgentDisplayName and TaskTitle are the observed names for the ids above,
	// read from the authorities that own them (configuration for the standing
	// agent definition, the DAG task's retained spec). They are absent when no
	// name was observed; a consumer then keeps the exact id and never derives a
	// name from an opaque identity. They never re-identify the proposal.
	AgentDisplayName string              `json:"agent_display_name,omitempty"`
	TaskTitle        string              `json:"task_title,omitempty"`
	Intent           string              `json:"intent"`
	State            ReviewProposalState `json:"state"`
	Revision         int64               `json:"revision"`
	CreatedAt        time.Time           `json:"created_at"`
	Repository       string              `json:"repository,omitempty"`
	BaseCommit       string              `json:"base_commit,omitempty"`
	HeadCommit       string              `json:"head_commit,omitempty"` // a shown commit range only
	Digest           string              `json:"digest"`
	Files            []ReviewFile        `json:"files,omitempty"`

	// NeedsPerson is the host's one answer to whether this change waits on the
	// person: his decision on a proposed change, or a recovery of a landing or
	// revert he started. A task's proposed change whose run owner has Full
	// access does not wait on him: it stays on the task's branch, listed and
	// reviewable on purpose, and nothing lands by itself. Every surface that
	// opens, counts or announces what needs the person reads this field.
	NeedsPerson bool `json:"needs_person"`
}
type ReviewDiffLine struct {
	Kind    ReviewDiffLineKind `json:"kind"`
	Text    string             `json:"text"`
	OldLine *int               `json:"old_line,omitempty"`
	NewLine *int               `json:"new_line,omitempty"`
}
type ReviewFileDiff struct {
	LocationID string           `json:"location_id,omitempty"`
	Path       string           `json:"path"`
	Binary     bool             `json:"binary"`
	TooLarge   bool             `json:"too_large,omitempty"`
	Added      int              `json:"added"`
	Removed    int              `json:"removed"`
	Lines      []ReviewDiffLine `json:"lines"`
	// Offset and TotalLines are set on a file read's reply: Lines are the rows
	// from Offset of TotalLines. The retained diff stores neither (omitempty
	// keeps its bytes, and so its manifest digest, unchanged).
	Offset     int `json:"offset,omitempty"`
	TotalLines int `json:"total_lines,omitempty"`
}
type ReviewReply struct {
	Recovery   *ReviewRecovery       `json:"recovery,omitempty"`
	Actions    []ReviewActionReceipt `json:"actions,omitempty"`
	Proposals  []ReviewProposal      `json:"proposals,omitempty"`
	Proposal   *ReviewProposal       `json:"proposal,omitempty"`
	Diff       *ReviewFileDiff       `json:"diff,omitempty"`
	HasMore    bool                  `json:"has_more"`
	NextCursor string                `json:"next_cursor,omitempty"`
}
type ReviewRecovery struct {
	RepositoryResults []ReviewRepositoryResult `json:"repository_results,omitempty"`
	State             ReviewRecoveryState      `json:"state"`
	Reason            string                   `json:"reason"`
	Commit            string                   `json:"commit,omitempty"`
	ObservedHead      string                   `json:"observed_head,omitempty"`
}
type ReviewReader interface {
	Query(context.Context, SurfaceEndpoint, ReviewQuery) (ReviewReply, error)
}
