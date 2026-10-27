package review

import (
	"context"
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
	book          *book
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
	s := &Store{workers: workers, endpoints: endpoints, log: log}
	if db != nil {
		s.book = newBook(db.Homes().Files, log)
	}
	return s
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
// Filesystem/Git reads happen outside the book lock; provenance is requalified
// before the proposal is retained.
func (s *Store) Publish(ctx context.Context, id seam.DAGWorkerIdentity, workspace string, request PublishRequest) (Proposal, error) {
	if s == nil || s.book == nil || s.workers == nil {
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
	var existing Proposal
	var found bool
	if err = s.book.with(func() (e error) { existing, found, e = s.book.replay(id, requestDigest); return }); err != nil || found {
		return existing, err
	}
	if _, _, err = s.qualifyPublicationTx(ctx, nil, id, request.FeedbackItemID); err != nil {
		return Proposal{}, err
	}
	snapshot, err := Capture(ctx, workspace, request.Paths)
	if err != nil {
		return Proposal{}, err
	}
	target, supersedes, err := s.qualifyPublicationTx(ctx, nil, id, request.FeedbackItemID)
	if err != nil {
		return Proposal{}, err
	}
	identity, err := json.Marshal(id)
	if err != nil {
		return Proposal{}, err
	}
	var proposal Proposal
	err = s.book.with(func() error {
		var e error
		if existing, found, e = s.book.replay(id, requestDigest); e != nil || found {
			return e
		}
		if supersedes != "" {
			prior, e := s.book.proposal(string(supersedes), string(target.PrincipalID))
			if e != nil {
				return e
			}
			if prior.Proposal.Snapshot.Repository != snapshot.Repository {
				return errors.New("review: replacement workspace differs from the reviewed repository")
			}
		}
		proposal = Proposal{ID: seam.NewOpaqueID(), SupersedesProposalID: supersedes, RunID: target.RunID, TaskID: target.TaskID, AttemptID: target.AttemptID,
			StandingAgentID: target.StandingAgentID, Intent: request.Intent, State: "proposed", Revision: 1, CreatedAt: time.Now().UTC(), Snapshot: snapshot}
		s.book.addProposal(&proposalRow{Principal: string(target.PrincipalID), RequestDigest: requestDigest, OperationID: string(id.OperationID),
			ToolCallID: id.ToolCallID, Identity: identity, OriginKind: "worker_proposal", Proposal: proposal})
		return nil
	})
	if err != nil || found {
		return existing, err
	}
	s.log.InfoContext(ctx, "review proposal published", "module", "review", "proposal_id", proposal.ID, "run_id", target.RunID, "task_id", target.TaskID, "attempt_id", target.AttemptID, "operation_id", id.OperationID, "digest", snapshot.Digest, "files", len(snapshot.Files))
	return proposal, nil
}

func (b *book) replay(id seam.DAGWorkerIdentity, requestDigest string) (Proposal, bool, error) {
	row := b.proposalByCall(string(id.OperationID), id.ToolCallID)
	if row == nil {
		return Proposal{}, false, nil
	}
	if row.RequestDigest != requestDigest {
		return Proposal{}, true, errors.New("review: changed publication replay")
	}
	return row.Proposal, true, nil
}

func (s *Store) Read(ctx context.Context, endpoint seam.SurfaceEndpoint, proposalID seam.OpaqueID) (Proposal, error) {
	if s == nil || s.book == nil || s.endpoints == nil {
		return Proposal{}, errors.New("review: read authority unavailable")
	}
	if err := s.endpoints.ValidateEndpointReadTx(ctx, nil, endpoint); err != nil {
		return Proposal{}, err
	}
	var proposal Proposal
	err := s.book.with(func() error {
		row, e := s.book.proposal(string(proposalID), string(endpoint.PrincipalID))
		if e == nil {
			proposal = row.Proposal
		}
		return e
	})
	return proposal, err
}
