package seam

import (
	"context"
	"time"
)

const SchemaRunReviewCapture = "gormlin.review.run-capture.v1"

type RunReviewSetRef struct {
	RunID           OpaqueID `json:"run_id"`
	SnapshotID      OpaqueID `json:"snapshot_id"`
	SourceSetID     OpaqueID `json:"source_set_id"`
	CatalogRevision int64    `json:"catalog_revision"`
	Digest          string   `json:"digest"`
}

type RunReviewSourceReference struct {
	RunArtifactSourceRef
	Digest string `json:"digest"`
}

type RunReviewFileSource struct {
	ArtifactID OpaqueID                   `json:"artifact_id"`
	Path       string                     `json:"path"`
	Sources    []RunReviewSourceReference `json:"sources"`
}

type RunReviewRepositorySource struct {
	LocationID string                `json:"location_id"`
	Repository string                `json:"repository"`
	Files      []RunReviewFileSource `json:"files"`
}

// RunReviewSetSource is host-resolved complete immutable catalog membership.
// Page capture commands carry its reference only, never these authority fields.
type RunReviewSetSource struct {
	Reference    RunReviewSetRef             `json:"reference"`
	PrincipalID  OpaqueID                    `json:"principal_id"`
	Parent       ConversationCoordinate      `json:"parent"`
	Binding      WorkBindingIntent           `json:"binding"`
	RouteModel   *RouteModelCoordinate       `json:"route_model,omitempty"`
	Repositories []RunReviewRepositorySource `json:"repositories"`
}

type RunReviewCaptureCommand struct {
	CommandID OpaqueID        `json:"command_id"`
	SourceSet RunReviewSetRef `json:"source_set"`
}

type RunReviewCaptureReply struct {
	CommandID OpaqueID       `json:"command_id"`
	Proposal  ReviewProposal `json:"proposal"`
	Replayed  bool           `json:"replayed"`
}

type RunReviewCapture interface {
	CaptureRunReview(context.Context, SurfaceEndpoint, RunReviewCaptureCommand) (RunReviewCaptureReply, error)
}

type ReviewWorkerProposalOrigin struct {
	RunID           OpaqueID `json:"run_id"`
	TaskID          OpaqueID `json:"task_id"`
	AttemptID       OpaqueID `json:"attempt_id"`
	StandingAgentID OpaqueID `json:"standing_agent_id"`
}

type RunReviewSetOrigin struct {
	Operator   SurfaceEndpoint        `json:"operator"`
	Parent     ConversationCoordinate `json:"parent"`
	SourceSet  RunReviewSetRef        `json:"source_set"`
	CapturedAt time.Time              `json:"captured_at"`
}

// Absent Origin remains a historical worker proposal, with its original fields.
type ReviewOrigin struct {
	Kind           string                      `json:"kind"`
	WorkerProposal *ReviewWorkerProposalOrigin `json:"worker_proposal,omitempty"`
	RunReviewSet   *RunReviewSetOrigin         `json:"run_review_set,omitempty"`
}

type ReviewRepositoryCapture struct {
	LocationID string       `json:"location_id"`
	Repository string       `json:"repository"`
	BaseCommit string       `json:"base_commit"`
	Digest     string       `json:"digest"`
	Files      []ReviewFile `json:"files"`
}
