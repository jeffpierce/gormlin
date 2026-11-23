package review

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RunProposalRow is one review proposal of a run as run artifacts read it;
// SnapshotJSON is the whole proposal document.
type RunProposalRow struct {
	ID           seam.OpaqueID
	SnapshotJSON string
	State        string
	Revision     int64
	CreatedAt    time.Time
}

// RunActionRow is one recorded review action of a proposal.
type RunActionRow struct {
	TaskID, Action, State, ReceiptJSON string
	CreatedAt                          time.Time
}

func runProposalRow(p *proposalRow) (RunProposalRow, error) {
	raw, err := json.Marshal(p.Proposal)
	if err != nil {
		return RunProposalRow{}, err
	}
	return RunProposalRow{ID: p.Proposal.ID, SnapshotJSON: string(raw), State: p.Proposal.State,
		Revision: p.Proposal.Revision, CreatedAt: p.Proposal.CreatedAt}, nil
}

// RunProposals lists a principal's proposals of a run in publication order.
func (s *Store) RunProposals(ctx context.Context, principal string, run seam.OpaqueID) ([]RunProposalRow, error) {
	if s == nil || s.book == nil {
		return nil, errors.New("review: proposal book unavailable")
	}
	if err := s.ready(ctx, "Store.RunProposals"); err != nil {
		return nil, err
	}
	var out []RunProposalRow
	err := s.book.with(func() error {
		for _, p := range s.book.proposals {
			if p.Proposal.RunID != run {
				continue
			}
			row, err := runProposalRow(p)
			if err != nil {
				return err
			}
			out = append(out, row)
		}
		return nil
	})
	return out, err
}

// RunProposal returns one proposal of a principal's run.
func (s *Store) RunProposal(ctx context.Context, proposal seam.OpaqueID, principal string, run seam.OpaqueID) (RunProposalRow, error) {
	if s == nil || s.book == nil {
		return RunProposalRow{}, errors.New("review: proposal book unavailable")
	}
	if err := s.ready(ctx, "Store.RunProposal"); err != nil {
		return RunProposalRow{}, err
	}
	var out RunProposalRow
	err := s.book.with(func() error {
		p, err := s.book.proposal(string(proposal), principal)
		if err != nil {
			return err
		}
		if p.Proposal.RunID != run {
			return errNotFound
		}
		out, err = runProposalRow(p)
		return err
	})
	return out, err
}

// LatestRunAction returns the newest action of one of the kinds on a proposal
// that carries a receipt; ok is false when there is none.
func (s *Store) LatestRunAction(ctx context.Context, proposal seam.OpaqueID, kinds ...string) (RunActionRow, bool, error) {
	if s == nil || s.book == nil {
		return RunActionRow{}, false, errors.New("review: proposal book unavailable")
	}
	if err := s.ready(ctx, "Store.LatestRunAction"); err != nil {
		return RunActionRow{}, false, err
	}
	var out RunActionRow
	var found bool
	err := s.book.with(func() error {
		for i := len(s.book.actions) - 1; i >= 0 && !found; i-- {
			a := s.book.actions[i]
			if a.ProposalID != string(proposal) || a.Receipt == "" {
				continue
			}
			for _, kind := range kinds {
				if a.Action == kind {
					out, found = RunActionRow{TaskID: a.Task, Action: a.Action, State: a.State, ReceiptJSON: a.Receipt, CreatedAt: a.CreatedAt}, true
					break
				}
			}
		}
		return nil
	})
	return out, found, err
}
