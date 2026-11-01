package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// errRunSourcesMissing is what every read fails with before composition has
// called SetRunSources.
var errRunSourcesMissing = errors.New("run artifacts: RunSources not connected at composition (Store.SetRunSources)")

type unavailableSources struct{}

func (unavailableSources) ReadRun(context.Context, seam.OpaqueID) (RunInfo, error) {
	return RunInfo{}, errRunSourcesMissing
}
func (unavailableSources) ReviewProposals(context.Context, string, seam.OpaqueID) ([]ProposalRow, error) {
	return nil, errRunSourcesMissing
}
func (unavailableSources) ReviewProposal(context.Context, seam.OpaqueID, string, seam.OpaqueID) (ProposalRow, error) {
	return ProposalRow{}, errRunSourcesMissing
}
func (unavailableSources) LatestReviewAction(context.Context, seam.OpaqueID, ...string) (ReviewActionRow, bool, error) {
	return ReviewActionRow{}, false, errRunSourcesMissing
}
func (unavailableSources) LogExports(context.Context, string, seam.OpaqueID) ([]LogExportRow, error) {
	return nil, errRunSourcesMissing
}

func (unavailableSources) AppendPublication(context.Context, seam.OpaqueID, json.RawMessage) error {
	return errRunSourcesMissing
}
func (unavailableSources) Publications(context.Context, seam.OpaqueID) ([]json.RawMessage, error) {
	return nil, errRunSourcesMissing
}

func (o OwnedRunSources) AppendPublication(ctx context.Context, run seam.OpaqueID, record json.RawMessage) error {
	return o.Runs.AppendRunPublication(ctx, run, record)
}

func (o OwnedRunSources) Publications(ctx context.Context, run seam.OpaqueID) ([]json.RawMessage, error) {
	return o.Runs.RunPublications(ctx, run)
}

// OwnedRunSources reads a run from its owners: the DAG run job
// (jobs/<run>.json) and the review book's per-run file (review/<run>.json).
type OwnedRunSources struct {
	Runs    *dag.Store
	Reviews *review.Store
	Log     *slog.Logger
}

func (o OwnedRunSources) ReadRun(ctx context.Context, run seam.OpaqueID) (RunInfo, error) {
	info, err := o.Runs.ReadRunArtifactInfo(ctx, run)
	if err != nil {
		return RunInfo{}, err
	}
	return RunInfo{Principal: info.Principal, Revision: info.Revision, CreatedAt: info.CreatedAt,
		ParentConversationID: string(info.Parent.ConversationID), ParentStandingAgentID: string(info.Parent.StandingAgentID),
		ParentHeadID: string(info.Parent.HeadID), ParentGeneration: int64(info.Parent.Generation), ParentBindingJSON: info.ParentBindingJSON}, nil
}

func (o OwnedRunSources) ReviewProposals(ctx context.Context, principal string, run seam.OpaqueID) ([]ProposalRow, error) {
	rows, err := o.Reviews.RunProposals(ctx, principal, run)
	if err != nil {
		return nil, err
	}
	out := make([]ProposalRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, ProposalRow{ID: r.ID, SnapshotJSON: r.SnapshotJSON, State: r.State, Revision: r.Revision, CreatedAt: r.CreatedAt})
	}
	return out, nil
}

func (o OwnedRunSources) ReviewProposal(ctx context.Context, proposal seam.OpaqueID, principal string, run seam.OpaqueID) (ProposalRow, error) {
	r, err := o.Reviews.RunProposal(ctx, proposal, principal, run)
	if err != nil {
		return ProposalRow{}, err
	}
	return ProposalRow{ID: r.ID, SnapshotJSON: r.SnapshotJSON, State: r.State, Revision: r.Revision, CreatedAt: r.CreatedAt}, nil
}

func (o OwnedRunSources) LatestReviewAction(ctx context.Context, proposal seam.OpaqueID, actions ...string) (ReviewActionRow, bool, error) {
	r, found, err := o.Reviews.LatestRunAction(ctx, proposal, actions...)
	if err != nil || !found {
		return ReviewActionRow{}, found, err
	}
	return ReviewActionRow{TaskID: r.TaskID, Action: r.Action, State: r.State, ReceiptJSON: r.ReceiptJSON, CreatedAt: r.CreatedAt}, true, nil
}

// LogExports has nothing to list: a DAG log export publishes its object and
// returns its receipt to the caller, and no export record is kept.
func (o OwnedRunSources) LogExports(_ context.Context, principal string, run seam.OpaqueID) ([]LogExportRow, error) {
	if o.Log != nil {
		o.Log.Debug("run artifacts: log export records are not retained", "module", "runartifacts", "run_id", run)
	}
	return nil, nil
}
