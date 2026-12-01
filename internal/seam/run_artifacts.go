package seam

import (
	"context"
	"time"
)

const (
	RunArtifactsQuerySchema = "gormlin.run_artifacts.query.v1"
	RunArtifactsOpenSchema  = "gormlin.run_artifacts.open.v1"
	RunArtifactPublishTool  = "run_artifacts"
)

type RunArtifactGroup string

const (
	RunArtifactUncommitted RunArtifactGroup = "uncommitted"
	RunArtifactCommitted   RunArtifactGroup = "committed"
	RunArtifactOutside     RunArtifactGroup = "outside"
	RunArtifactEvidence    RunArtifactGroup = "evidence"
)

type RunArtifactsQuery struct {
	RunID      OpaqueID `json:"run_id"`
	SnapshotID OpaqueID `json:"snapshot_id,omitempty"`
	Cursor     string   `json:"cursor,omitempty"`
	// Refresh asks for the working tree to be observed again. The working tree
	// publishes no change of its own, so the page sets it when the person can
	// have changed files outside Gormlin: when the view opens, on window focus,
	// and on Refresh. Without it, an unchanged run answers from the catalog
	// already built. It applies only to a query without SnapshotID.
	Refresh bool `json:"refresh,omitempty"`
}

type RunArtifactSourceRef struct {
	SourceID    OpaqueID  `json:"source_id"`
	SourceKind  string    `json:"source_kind"`
	Publication OpaqueID  `json:"publication_id,omitempty"`
	TaskID      OpaqueID  `json:"task_id,omitempty"`
	AttemptID   OpaqueID  `json:"attempt_id,omitempty"`
	Revision    int64     `json:"revision,omitempty"`
	ObservedAt  time.Time `json:"observed_at,omitempty"`
}

type RunArtifactAgentAttribution struct {
	StandingAgentID OpaqueID               `json:"standing_agent_id"`
	DisplayName     string                 `json:"display_name,omitempty"`
	Sources         []RunArtifactSourceRef `json:"sources"`
}

type RunArtifactFile struct {
	ArtifactID  OpaqueID         `json:"artifact_id"`
	Group       RunArtifactGroup `json:"group"`
	Kind        RunArtifactKind  `json:"kind"`
	LocationID  string           `json:"location_id"`
	Repository  string           `json:"repository,omitempty"`
	Path        string           `json:"path"`
	DisplayPath string           `json:"display_path,omitempty"`
	State       RunArtifactState `json:"state"`
	// AgentName remains for older consumers when one observed attribution is unambiguous.
	AgentName           string                        `json:"agent_name,omitempty"`
	AgentAttributions   []RunArtifactAgentAttribution `json:"agent_attributions,omitempty"`
	ShortCommit         string                        `json:"short_commit,omitempty"`
	ExitCode            *int                          `json:"exit_code,omitempty"`
	ReferenceCoordinate *ConversationCoordinate       `json:"reference_coordinate,omitempty"`
	VersionID           OpaqueID                      `json:"version_id,omitempty"`
	Action              *RunArtifactAction            `json:"action,omitempty"`
	// Revert is the landed change a committed file came from, present while
	// that change is one the review host reverts.
	Revert  *RunArtifactRevert     `json:"revert,omitempty"`
	Sources []RunArtifactSourceRef `json:"sources"`
}

// RunArtifactRevert names the exact landed change a review revert command
// targets. The review host admits or refuses the revert; this only offers it.
type RunArtifactRevert struct {
	ProposalID OpaqueID `json:"proposal_id"`
	Revision   int64    `json:"revision"`
	Digest     string   `json:"digest"`
}

// RunArtifactAction is a host-qualified effect target, never inferred from
// source ordering by a client.
type RunArtifactAction struct {
	Kind       RunArtifactActionKind `json:"kind"`
	SourceID   OpaqueID              `json:"source_id"`
	VersionID  OpaqueID              `json:"version_id,omitempty"`
	ProposalID OpaqueID              `json:"proposal_id,omitempty"`
	LocationID string                `json:"location_id,omitempty"`
	Revision   int64                 `json:"revision,omitempty"`
	Digest     string                `json:"digest,omitempty"`
	Path       string                `json:"path,omitempty"`
}

type RunArtifactResource struct {
	ResourceID OpaqueID               `json:"resource_id"`
	Kind       string                 `json:"kind"`
	Label      string                 `json:"label"`
	Coverage   *JobOutputCoverage     `json:"coverage,omitempty"`
	Sources    []RunArtifactSourceRef `json:"sources"`
}

type RunArtifactIssue struct {
	Source   string   `json:"source"`
	Identity OpaqueID `json:"identity,omitempty"`
	Code     string   `json:"code"`
}

type RunArtifactsReply struct {
	RunID            OpaqueID                  `json:"run_id"`
	SnapshotID       OpaqueID                  `json:"snapshot_id"`
	CatalogRevision  int64                     `json:"catalog_revision"`
	ObservedAt       time.Time                 `json:"observed_at"`
	FileCount        *int                      `json:"file_count,omitempty"`
	UncommittedCount *int                      `json:"uncommitted_count,omitempty"`
	ResourceCount    *int                      `json:"resource_count,omitempty"`
	SourceSetID      OpaqueID                  `json:"source_set_id,omitempty"`
	SourceSetDigest  string                    `json:"source_set_digest,omitempty"`
	Files            []RunArtifactFile         `json:"files"`
	Resources        []RunArtifactResource     `json:"resources"`
	Issues           []RunArtifactIssue        `json:"issues"`
	OpenReceipts     []RunArtifactsOpenReceipt `json:"open_receipts"`
	HasMore          bool                      `json:"has_more"`
	NextCursor       string                    `json:"next_cursor,omitempty"`
}

type RunArtifactsOpenCommand struct {
	CommandID        OpaqueID              `json:"command_id"`
	RunID            OpaqueID              `json:"run_id"`
	SnapshotID       OpaqueID              `json:"snapshot_id"`
	ArtifactID       OpaqueID              `json:"artifact_id"`
	SourceID         OpaqueID              `json:"source_id"`
	Action           RunArtifactActionKind `json:"action"`
	TranscriptOffset *int64                `json:"transcript_offset,omitempty"`
	OutputCursor     *int64                `json:"output_cursor,omitempty"`
	VersionID        OpaqueID              `json:"version_id,omitempty"`
	LocationID       string                `json:"location_id,omitempty"`
}

type RunArtifactsOpenReceipt struct {
	CommandID      OpaqueID                   `json:"command_id"`
	RunID          OpaqueID                   `json:"run_id"`
	ArtifactID     OpaqueID                   `json:"artifact_id"`
	SourceID       OpaqueID                   `json:"source_id"`
	LocationID     string                     `json:"location_id,omitempty"`
	Effect         RunArtifactOpenEffect      `json:"effect"`
	State          RunArtifactOpenState       `json:"state"`
	ProposalID     OpaqueID                   `json:"proposal_id,omitempty"`
	Revision       int64                      `json:"revision,omitempty"`
	Digest         string                     `json:"digest,omitempty"`
	Path           string                     `json:"path,omitempty"`
	ErrorCode      string                     `json:"error_code,omitempty"`
	ErrorMessage   string                     `json:"error_message,omitempty"`
	ErrorRemedy    string                     `json:"error_remedy,omitempty"`
	Diff           *ReviewFileDiff            `json:"diff,omitempty"`
	TranscriptPage *RunArtifactTranscriptPage `json:"transcript_page,omitempty"`
	OutputPage     *JobOutputPage             `json:"output_page,omitempty"`
}

// RunArtifactTranscriptPage is an on-demand view, not durable evidence.
type RunArtifactTranscriptPage struct {
	Text       string `json:"text"`
	NextOffset int64  `json:"next_offset"`
	HasMore    bool   `json:"has_more"`
}

type RunArtifactFileInput struct {
	Path           string `json:"path"`
	LocationIntent string `json:"location_intent"`
	Repository     string `json:"repository,omitempty"`
}

type RunArtifactCommitInput struct {
	Commit     string   `json:"commit"`
	Repository string   `json:"repository,omitempty"`
	Paths      []string `json:"paths"`
}

type RunArtifactResourceInput struct {
	Kind       string   `json:"kind"`
	ResourceID OpaqueID `json:"resource_id"`
	AttemptID  OpaqueID `json:"attempt_id,omitempty"`
}

type RunArtifactPublishCommand struct {
	RunID     OpaqueID                   `json:"run_id"`
	Intent    string                     `json:"intent"`
	Files     []RunArtifactFileInput     `json:"files,omitempty"`
	Commits   []RunArtifactCommitInput   `json:"commits,omitempty"`
	Resources []RunArtifactResourceInput `json:"resources,omitempty"`
}

type RunArtifactPublication struct {
	RunID         OpaqueID `json:"run_id"`
	PublicationID OpaqueID `json:"publication_id"`
	Files         int      `json:"files"`
	Resources     int      `json:"resources"`
}

type RunArtifactCaller struct {
	Endpoint        SurfaceEndpoint
	RunID           OpaqueID
	PrincipalID     OpaqueID
	OperationID     OpaqueID
	ToolCallID      string
	StandingAgentID OpaqueID
	ConfigRevision  ConfigRevision
	Origin          AcceptedOrigin
	Workspace       *DAGRunWorkspace
	RunWorkspace    *DAGRunWorkspace `json:"run_workspace,omitempty"`
	TaskID          OpaqueID
	AttemptID       OpaqueID
	WorkOriginID    OpaqueID
	RunRevision     int64
}

type RunArtifactCallerQualifier interface {
	QualifyRunArtifactCaller(context.Context, RunArtifactCaller) (RunArtifactCaller, error)
}

type RunArtifactsControl interface {
	QueryRunArtifacts(context.Context, SurfaceEndpoint, RunArtifactsQuery) (RunArtifactsReply, error)
	OpenRunArtifact(context.Context, SurfaceEndpoint, RunArtifactsOpenCommand) (RunArtifactsOpenReceipt, error)
}

type RunArtifactPublisher interface {
	PublishRunArtifacts(context.Context, RunArtifactCaller, RunArtifactPublishCommand) (RunArtifactPublication, error)
}

type RunArtifactEvidenceCapture struct {
	RunID      OpaqueID
	ResourceID OpaqueID
	AttemptID  OpaqueID
}

type RunArtifactEvidenceReceipt struct {
	RunID         OpaqueID
	PublicationID OpaqueID
	ArtifactID    OpaqueID
	SourceID      OpaqueID
	Path          string
	Digest        string
	Size          int64
	ExitObserved  bool
	ExitCode      *int
}

// RunTranscriptTarget is one accepted parent or qualified Jobs work invocation
// whose durable conversation transcript belongs to this retained run.
type RunTranscriptTarget struct {
	RunID           OpaqueID `json:"run_id"`
	TaskID          OpaqueID `json:"task_id,omitempty"`
	AttemptID       OpaqueID `json:"attempt_id,omitempty"`
	WorkOriginID    OpaqueID `json:"work_origin_id,omitempty"`
	OperationID     OpaqueID `json:"operation_id,omitempty"`
	ConversationID  OpaqueID `json:"conversation_id"`
	StandingAgentID OpaqueID `json:"standing_agent_id"`
	HeadID          OpaqueID `json:"head_id"`
	Generation      int      `json:"generation"`
	Sequence        uint64   `json:"sequence,omitempty"`
}

type RunArtifactEvidenceExporter interface {
	CaptureRunArtifactEvidence(context.Context, RunArtifactEvidenceCapture) (RunArtifactEvidenceReceipt, error)
}
