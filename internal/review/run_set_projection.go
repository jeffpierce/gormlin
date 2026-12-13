package review

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func projectRunSet(proposal Proposal) seam.ReviewProposal {
	out := seam.ReviewProposal{ID: proposal.ID, RunID: proposal.RunID, Origin: proposal.Origin, Intent: proposal.Intent,
		State: seam.ReviewProposalState(proposal.State), Revision: proposal.Revision, CreatedAt: proposal.CreatedAt, Digest: proposal.RunSet.Digest}
	for _, repository := range proposal.RunSet.Repositories {
		part := project(Proposal{Snapshot: repository.Snapshot})
		for i := range part.Files {
			part.Files[i].Sources = repository.Files[i].Sources
		}
		out.RepositoryCaptures = append(out.RepositoryCaptures, seam.ReviewRepositoryCapture{LocationID: repository.LocationID,
			Repository: repository.Snapshot.Repository, BaseCommit: repository.Snapshot.BaseCommit, Digest: repository.Snapshot.Digest, Files: part.Files})
	}
	return out
}

func (p *Proposal) verifyOrigin() error {
	// The content digests are checked (they stop landing content other than
	// what was reviewed); the origin fields are this book's own record.
	if p.RunSet == nil {
		return p.Snapshot.Verify()
	}
	if p.Origin == nil || p.Origin.RunReviewSet == nil {
		return errors.New("review: run set proposal has no origin")
	}
	if err := p.RunSet.Verify(); err != nil {
		return err
	}
	if len(p.RunSet.Repositories) == 1 {
		p.Snapshot = p.RunSet.Repositories[0].Snapshot // Existing single-repo effect engine; never a fake worker.
	}
	return nil
}

func runSetFile(proposal Proposal, location, path string) (FileDiff, error) {
	for _, repository := range proposal.RunSet.Repositories {
		if location != repository.LocationID {
			continue
		}
		for _, file := range repository.Snapshot.Files {
			if file.Path == path {
				diff := file.Diff
				diff.LocationID = location
				return diff, nil
			}
		}
	}
	return FileDiff{}, errors.New("review: file is not qualified by that captured repository/location and literal path")
}
