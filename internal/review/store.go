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
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type WorkerQualifier interface {
	QualifyWorkerTarget(context.Context, seam.DAGWorkerIdentity) (seam.DAGWorkerTarget, error)
}
type Store struct {
	book          *book
	conversations *conversation.Store
	workers       WorkerQualifier
	agentNames    AgentNameReader
	runCatalog    RunReviewCatalog
	worktrees     seam.WorktreeResolver
	ownerTier     RunOwnerTier
	approvalNotes approvalNotes
	log           *slog.Logger
}

// SetConversationStore installs the canonical inbox authority used to qualify
// a feedback item against its shared accepted operation.
func (s *Store) SetConversationStore(conversations *conversation.Store) {
	if s != nil && s.conversations == nil && conversations != nil {
		s.conversations = conversations
		setConversationEvidence(conversations)
	}
}

func NewStore(db *homes.Homes, workers WorkerQualifier, log *slog.Logger) *Store {
	if log == nil {
		log = slog.Default()
	}
	s := &Store{workers: workers, log: log}
	if db != nil {
		s.book = newBook(db.Jobs, log)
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
	// Worktree is set when the work was done in a DAG worker worktree: landing
	// commits to its task branch and merges that branch onto the base branch.
	Worktree *seam.WorktreeOrigin `json:"worktree,omitempty"`
}

// Publish is called by a host tool with its stamped worker and workspace.
// Filesystem/Git reads happen outside the book lock; provenance is requalified
// before the proposal is retained.
func (s *Store) Publish(ctx context.Context, id seam.DAGWorkerIdentity, workspace string, request PublishRequest) (Proposal, error) {
	if s == nil || s.book == nil || s.workers == nil {
		return Proposal{}, errors.New("review: publication authority unavailable")
	}
	if err := s.ready(ctx, "Store.Publish (review_publish)"); err != nil {
		return Proposal{}, err
	}
	if id.OperationID == "" || id.ToolCallID == "" || !utf8.ValidString(request.Intent) || strings.TrimSpace(request.Intent) == "" || len(request.Intent) > 4096 || len(request.Paths) == 0 || len(request.Paths) > MaxFiles || len(request.FeedbackItemID) > 512 {
		return Proposal{}, errors.New("review: invalid publication identity or manifest")
	}
	var existing Proposal
	var found bool
	if err := s.book.with(func() (e error) { existing, found, e = s.book.replay(id); return }); err != nil || found {
		return existing, err
	}
	target, supersedes, err := s.qualifyPublication(ctx, id, request.FeedbackItemID)
	if err != nil {
		return Proposal{}, err
	}
	var worktree *seam.WorktreeOrigin
	if s.worktrees != nil {
		if worktree, err = s.worktrees.WorktreeOf(target.RunID, target.TaskID, target.AttemptID); err != nil {
			return Proposal{}, err
		}
	}
	var snapshot Snapshot
	if worktree != nil {
		snapshot, err = s.captureWorktreePublication(ctx, workspace, *worktree)
	} else {
		snapshot, err = Capture(ctx, workspace, request.Paths)
	}
	if err != nil {
		return Proposal{}, err
	}
	current, currentSupersedes, err := s.qualifyPublication(ctx, id, request.FeedbackItemID)
	if err != nil {
		return Proposal{}, err
	}
	if current != target || currentSupersedes != supersedes {
		return Proposal{}, errors.New("review: publication origin changed during capture")
	}
	if worktree != nil {
		latest, e := s.worktrees.WorktreeOf(target.RunID, target.TaskID, target.AttemptID)
		if e != nil {
			return Proposal{}, e
		}
		if latest == nil || *latest != *worktree {
			return Proposal{}, errors.New("review: worktree ownership changed during capture")
		}
	}
	identity, err := json.Marshal(id)
	if err != nil {
		return Proposal{}, err
	}
	var proposal Proposal
	err = s.book.admit(func() error {
		var e error
		if existing, found, e = s.book.replay(id); e != nil || found {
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
			StandingAgentID: target.StandingAgentID, Intent: request.Intent, State: "proposed", Revision: 1, CreatedAt: time.Now().UTC(), Snapshot: snapshot, Worktree: worktree}
		s.book.addProposal(&proposalRow{Principal: string(target.PrincipalID), OperationID: string(id.OperationID),
			ToolCallID: id.ToolCallID, Identity: identity, OriginKind: "worker_proposal", Proposal: proposal})
		return nil
	})
	if err != nil || found {
		return existing, err
	}
	s.log.InfoContext(ctx, "review proposal published", "module", "review", "proposal_id", proposal.ID, "run_id", target.RunID, "task_id", target.TaskID, "attempt_id", target.AttemptID, "operation_id", id.OperationID, "digest", snapshot.Digest, "files", len(snapshot.Files))
	return proposal, nil
}

func (b *book) replay(id seam.DAGWorkerIdentity) (Proposal, bool, error) {
	row := b.proposalByCall(string(id.OperationID), id.ToolCallID)
	if row == nil {
		return Proposal{}, false, nil
	}
	return row.Proposal, true, nil
}

func (s *Store) Read(ctx context.Context, endpoint seam.SurfaceEndpoint, proposalID seam.OpaqueID) (Proposal, error) {
	if s == nil || s.book == nil {
		return Proposal{}, errors.New("review: read authority unavailable")
	}
	if err := s.ready(ctx, "Store.Read"); err != nil {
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

// CanCleanupWorktree is the review book's release gate for a worker checkout.
// Proposed, feedback-requested and recoverable effect states still have live
// readers; only a rejected or landed proposal has released its exact origin.
func (s *Store) CanCleanupWorktree(ctx context.Context, runID, taskID, attemptID, proposalID seam.OpaqueID, principal string) (bool, error) {
	if s == nil || s.book == nil {
		return false, errors.New("review: cleanup release state unavailable")
	}
	if err := s.ready(ctx, "CanCleanupWorktree"); err != nil {
		return false, err
	}
	allowed := true
	err := s.book.with(func() error {
		found := false
		superseded := map[seam.OpaqueID]bool{}
		for _, row := range s.book.proposals {
			p := row.Proposal
			if p.RunID == runID && p.TaskID == taskID && p.AttemptID == attemptID && p.SupersedesProposalID != "" {
				superseded[p.SupersedesProposalID] = true
			}
		}
		for _, row := range s.book.proposals {
			p := row.Proposal
			if p.RunID != runID || p.TaskID != taskID || p.AttemptID != attemptID || p.Worktree == nil {
				continue
			}
			if row.Principal != principal || (proposalID != "" && p.ID != proposalID) {
				return errors.New("review: cleanup proposal identity changed")
			}
			found = true
			if !superseded[p.ID] && p.State != "rejected" && p.State != "landed" {
				allowed = false
			}
		}
		if proposalID != "" && !found {
			return errNotFound
		}
		return nil
	})
	return allowed, err
}
