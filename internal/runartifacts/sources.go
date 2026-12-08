package runartifacts

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RunSources reads what other owners keep about a run: the DAG run job, its
// review proposals and review actions, and its exported logs. Nothing here is
// stored by this package.
type RunSources interface {
	ReadRun(ctx context.Context, run seam.OpaqueID) (RunInfo, error)
	ReviewProposals(ctx context.Context, principal string, run seam.OpaqueID) ([]ProposalRow, error)
	// ReviewProposalFile returns the proposal with only its files at path:
	// their after bytes and manifests, no diff lines, digests as stored.
	ReviewProposalFile(ctx context.Context, proposal seam.OpaqueID, principal string, run seam.OpaqueID, path string) (ProposalRow, error)
	// LatestReviewAction returns the newest recorded action of the proposal
	// with a receipt and one of the named actions; ok is false when none.
	LatestReviewAction(ctx context.Context, proposal seam.OpaqueID, actions ...string) (ReviewActionRow, bool, error)
	LogExports(ctx context.Context, principal string, run seam.OpaqueID) ([]LogExportRow, error)
	// AppendPublication keeps one publication record in the run's job body;
	// Publications returns the kept records, oldest first.
	AppendPublication(ctx context.Context, run seam.OpaqueID, record json.RawMessage) error
	Publications(ctx context.Context, run seam.OpaqueID) ([]json.RawMessage, error)
}

type RunInfo struct {
	State                                                     string // the DAG run state; Finished says whether it has ended
	Principal                                                 string
	Revision                                                  int64
	CreatedAt                                                 time.Time
	ParentConversationID, ParentStandingAgentID, ParentHeadID string
	ParentGeneration                                          int64
	ParentBindingJSON                                         string
}

type ProposalRow struct {
	ID           seam.OpaqueID
	SnapshotJSON string
	State        string
	Revision     int64
	CreatedAt    time.Time
}

type ReviewActionRow struct {
	TaskID, Action, State, ReceiptJSON string
	CreatedAt                          time.Time
}

type LogExportRow struct {
	CommandID, ReceiptID, Path, Digest, MediaType string
	Size                                          int64
	CreatedAt                                     time.Time
	RunRevision                                   int64
}

// Finished reports whether the run has ended (completed, failed, cancelled or interrupted); anything else
// (running, paused, held) can still change its transcripts.
func (r RunInfo) Finished() bool {
	switch r.State {
	case "completed", "failed", "cancelled", "interrupted":
		return true
	}
	return false
}

// SetRunSources connects the owners of run, review and log-export state.
func (s *Store) SetRunSources(sources RunSources) {
	if s != nil && sources != nil {
		s.sources = sources
	}
}
