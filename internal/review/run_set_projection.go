package review

import (
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func projectRunSet(proposal Proposal) seam.ReviewProposal {
	out := seam.ReviewProposal{ID: proposal.ID, RunID: proposal.RunID, Origin: proposal.Origin, Intent: proposal.Intent,
		State: proposal.State, Revision: proposal.Revision, CreatedAt: proposal.CreatedAt, Digest: proposal.RunSet.Digest}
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
	if p.RunSet == nil {
		if p.Origin != nil && p.Origin.Kind != "worker_proposal" {
			return errors.New("review: worker proposal has an inconsistent origin")
		}
		return p.Snapshot.Verify()
	}
	if p.Origin == nil || p.Origin.Kind != "run_review_set" || p.Origin.WorkerProposal != nil || p.Origin.RunReviewSet == nil ||
		p.TaskID != "" || p.AttemptID != "" || p.StandingAgentID != "" {
		return errors.New("review: run set has an inconsistent aggregate origin")
	}
	origin := p.Origin.RunReviewSet
	if origin.SourceSet != p.RunSet.Source.Reference || p.RunID != origin.SourceSet.RunID || origin.Operator.PrincipalID != p.RunSet.Source.PrincipalID ||
		origin.Parent != p.RunSet.Source.Parent || !origin.CapturedAt.Equal(p.CreatedAt) {
		return errors.New("review: run set origin differs from its retained capture")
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
