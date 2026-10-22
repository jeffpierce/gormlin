package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type WorkerQualifier interface {
	QualifyWorkerTargetTx(context.Context, *ledger.WriteTx, seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error)
}
type EndpointVerifier interface {
	ValidateEndpointReadTx(context.Context, *ledger.ReadTx, seam.SurfaceEndpoint) error
	ValidateEndpointTx(context.Context, *ledger.WriteTx, seam.SurfaceEndpoint) error
}
type Store struct {
	ledger        *ledger.Ledger
	conversations *conversation.Store
	workers       WorkerQualifier
	endpoints     EndpointVerifier
	agentNames    AgentNameReader
	runCatalog    RunReviewCatalog
	log           *slog.Logger
}

// SetConversationStore installs the canonical inbox authority used to qualify
// a feedback item against its shared accepted operation.
func (s *Store) SetConversationStore(conversations *conversation.Store) {
	if s != nil && s.conversations == nil {
		s.conversations = conversations
	}
}

func NewStore(db *ledger.Ledger, workers WorkerQualifier, endpoints EndpointVerifier, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	return &Store{ledger: db, workers: workers, endpoints: endpoints, log: log}
}

type PublishRequest struct {
	Intent         string        `json:"intent"`
	Paths          []string      `json:"paths"`
	FeedbackItemID seam.OpaqueID `json:"feedback_item_id,omitempty"`
}
type Proposal struct {
	Origin               *seam.ReviewOrigin `json:"origin,omitempty"`
	RunSet               *RunSetSnapshot    `json:"run_set,omitempty"`
	SupersedesProposalID seam.OpaqueID      `json:"supersedes_proposal_id,omitempty"`
	ID                   seam.OpaqueID      `json:"proposal_id"`
	RunID                seam.OpaqueID      `json:"run_id"`
	TaskID               seam.OpaqueID      `json:"task_id,omitempty"`
	AttemptID            seam.OpaqueID      `json:"attempt_id,omitempty"`
	StandingAgentID      seam.OpaqueID      `json:"standing_agent_id,omitempty"`
	Intent               string             `json:"intent"`
	State                string             `json:"state"`
	Revision             int64              `json:"revision"`
	CreatedAt            time.Time          `json:"created_at"`
	Snapshot             Snapshot           `json:"snapshot"`
}

// Publish is called by a host tool with its stamped worker and workspace.
// Filesystem/Git reads happen outside the writer; provenance is requalified
// inside the final writer before any durable proposal exists.
func (s *Store) Publish(ctx context.Context, id seam.DAGWorkerIdentity, workspace string, request PublishRequest) (Proposal, error) {
	if s == nil || s.ledger == nil || s.workers == nil {
		return Proposal{}, errors.New("review: publication authority unavailable")
	}
	if id.OperationID == "" || id.ToolCallID == "" || !utf8.ValidString(request.Intent) || strings.TrimSpace(request.Intent) == "" || len(request.Intent) > 4096 || len(request.Paths) == 0 || len(request.Paths) > MaxFiles || len(request.FeedbackItemID) > 512 {
		return Proposal{}, errors.New("review: invalid publication identity or manifest")
	}
	raw, err := json.Marshal(struct {
		Identity  seam.DAGWorkerIdentity
		Workspace string
		Request   PublishRequest
	}{id, workspace, request})
	if err != nil {
		return Proposal{}, err
	}
	requestDigest := digest(raw)
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return Proposal{}, err
	}
	existing, found, err := replay(ctx, tx, id, requestDigest)
	if err != nil || found {
		_ = tx.Rollback()
		return existing, err
	}
	_, _, err = s.qualifyPublicationTx(ctx, tx, id, request.FeedbackItemID)
	_ = tx.Rollback()
	if err != nil {
		return Proposal{}, err
	}
	snapshot, err := Capture(ctx, workspace, request.Paths)
	if err != nil {
		return Proposal{}, err
	}
	tx, err = s.ledger.BeginWrite(ctx)
	if err != nil {
		return Proposal{}, err
	}
	defer tx.Rollback()
	existing, found, err = replay(ctx, tx, id, requestDigest)
	if err != nil || found {
		return existing, err
	}
	target, supersedes, err := s.qualifyPublicationTx(ctx, tx, id, request.FeedbackItemID)
	if err != nil {
		return Proposal{}, err
	}
	if supersedes != "" {
		var repository string
		if err := tx.QueryRow(ctx, `SELECT json_extract(snapshot_json,'$.snapshot.repository') FROM review_proposals WHERE proposal_id=? AND principal_id=?`, string(supersedes), string(target.PrincipalID)).Scan(&repository); err != nil {
			return Proposal{}, err
		}
		if repository != snapshot.Repository {
			return Proposal{}, errors.New("review: replacement workspace differs from the reviewed repository")
		}
	}
	proposal := Proposal{ID: seam.NewOpaqueID(), SupersedesProposalID: supersedes, RunID: target.RunID, TaskID: target.TaskID, AttemptID: target.AttemptID,
		StandingAgentID: target.StandingAgentID, Intent: request.Intent, State: "proposed", Revision: 1, CreatedAt: time.Now().UTC(), Snapshot: snapshot}
	encoded, err := json.Marshal(proposal)
	if err != nil {
		return Proposal{}, err
	}
	identity, err := json.Marshal(id)
	if err != nil {
		return Proposal{}, err
	}
	projection, err := json.Marshal(project(proposal))
	if err != nil {
		return Proposal{}, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO review_proposals(proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json) VALUES(?,?,?,?,?,?,?,?,?,?,?,'proposed',1,?,?)`,
		string(proposal.ID), string(target.PrincipalID), string(target.RunID), string(target.TaskID), string(target.AttemptID), string(id.OperationID), id.ToolCallID, requestDigest, string(identity), request.Intent, string(encoded), proposal.CreatedAt.Format(time.RFC3339Nano), string(projection))
	if err != nil {
		return Proposal{}, err
	}
	if err = tx.Commit(); err != nil {
		return Proposal{}, err
	}
	s.log.InfoContext(ctx, "review proposal published", "module", "review", "proposal_id", proposal.ID, "run_id", target.RunID, "task_id", target.TaskID, "attempt_id", target.AttemptID, "operation_id", id.OperationID, "digest", snapshot.Digest, "files", len(snapshot.Files))
	return proposal, nil
}

func replay(ctx context.Context, tx *ledger.WriteTx, id seam.DAGWorkerIdentity, requestDigest string) (Proposal, bool, error) {
	var raw, savedDigest string
	err := tx.QueryRow(ctx, `SELECT request_digest,snapshot_json FROM review_proposals WHERE operation_id=? AND tool_call_id=?`, string(id.OperationID), id.ToolCallID).Scan(&savedDigest, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Proposal{}, false, nil
	}
	if err != nil {
		return Proposal{}, false, err
	}
	if savedDigest != requestDigest {
		return Proposal{}, true, errors.New("review: changed publication replay")
	}
	proposal, err := decodeProposal(raw)
	return proposal, true, err
}
func decodeProposal(raw string) (Proposal, error) {
	var proposal Proposal
	if err := json.Unmarshal([]byte(raw), &proposal); err != nil {
		return proposal, err
	}
	return proposal, proposal.verifyOrigin()
}

func (s *Store) Read(ctx context.Context, endpoint seam.SurfaceEndpoint, proposalID seam.OpaqueID) (Proposal, error) {
	if s == nil || s.ledger == nil || s.endpoints == nil {
		return Proposal{}, errors.New("review: read authority unavailable")
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return Proposal{}, err
	}
	defer tx.Close()
	if err = s.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
		return Proposal{}, err
	}
	var raw, state string
	var revision int64
	err = tx.QueryRow(ctx, `SELECT snapshot_json,state,revision FROM review_proposals WHERE proposal_id=? AND principal_id=?`, string(proposalID), string(endpoint.PrincipalID)).Scan(&raw, &state, &revision)
	if err != nil {
		return Proposal{}, err
	}
	proposal, err := decodeProposal(raw)
	proposal.State, proposal.Revision = state, revision
	return proposal, err
}
