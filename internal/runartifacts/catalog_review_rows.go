package runartifacts

import (
	"context"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RunReviewRows is one read of a run's changesets and their recorded actions,
// actions oldest first.
type RunReviewRows struct {
	Proposals []ProposalRow
	Actions   []RunReviewAction
	Changes   uint64 // the reader's change count as of these rows
}

// RunReviewAction is one recorded action of a run's changeset.
type RunReviewAction struct {
	ProposalID seam.OpaqueID
	ReviewActionRow
}

// runReviewReader reads a run's changesets and actions in one call and counts
// the review book's changes, so an unchanged review is not read again.
// OwnedRunSources implements it; a RunSources without it is read per call.
type runReviewReader interface {
	RunReview(ctx context.Context, principal string, run seam.OpaqueID) (RunReviewRows, error)
	ReviewChanges() uint64
}

// runReview is what one catalog build reads of a run's review: its changesets
// and, for each, the newest action of the kinds asked for.
type runReview struct {
	proposals []ProposalRow
	actions   []RunReviewAction
	whole     bool   // actions holds every action of the run
	changes   uint64 // the reader's change count as of this read
	err       error
	sources   RunSources
	memo      map[string]latestAction
}

type latestAction struct {
	row   ReviewActionRow
	found bool
	err   error
}

func (s *Store) readRunReview(ctx context.Context, principal string, run seam.OpaqueID) *runReview {
	if reader, ok := s.sources.(runReviewReader); ok {
		rows, err := reader.RunReview(ctx, principal, run)
		return &runReview{proposals: rows.Proposals, actions: rows.Actions, whole: true, changes: rows.Changes, err: err}
	}
	proposals, err := s.sources.ReviewProposals(ctx, principal, run)
	return &runReview{proposals: proposals, err: err, sources: s.sources, memo: map[string]latestAction{}}
}

// latest is the newest action of the changeset with a receipt and one of the
// kinds; found is false when there is none.
func (r *runReview) latest(ctx context.Context, proposal seam.OpaqueID, kinds ...string) (ReviewActionRow, bool, error) {
	if r.whole {
		for i := len(r.actions) - 1; i >= 0; i-- {
			action := r.actions[i]
			if action.ProposalID == proposal && action.ReceiptJSON != "" && oneOf(action.Action, kinds...) {
				return action.ReviewActionRow, true, nil
			}
		}
		return ReviewActionRow{}, false, nil
	}
	key := string(proposal) + "\x00" + strings.Join(kinds, "\x00")
	if hit, ok := r.memo[key]; ok {
		return hit.row, hit.found, hit.err
	}
	row, found, err := r.sources.LatestReviewAction(ctx, proposal, kinds...)
	r.memo[key] = latestAction{row: row, found: found, err: err}
	return row, found, err
}

// fingerprint names everything of the review a catalog shows: each
// changeset's identity, state, revision and manifest, and each action.
func (r *runReview) fingerprint() string {
	var b strings.Builder
	if r.err != nil {
		fmt.Fprintf(&b, "error:%s\n", r.err.Error())
	}
	for _, p := range r.proposals {
		fmt.Fprintf(&b, "p:%s:%s:%d:%s\n", p.ID, p.State, p.Revision, digestString(p.SnapshotJSON))
	}
	for _, a := range r.actions {
		fmt.Fprintf(&b, "a:%s:%s:%s:%s:%s:%s\n", a.ProposalID, a.TaskID, a.Action, a.State, a.CreatedAt.UTC().Format("2006-01-02T15:04:05.999999999"), digestString(a.ReceiptJSON))
	}
	return digestString(b.String())
}
