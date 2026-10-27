package review

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) CaptureRunReview(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.RunReviewCaptureCommand) (seam.RunReviewCaptureReply, error) {
	var out seam.RunReviewCaptureReply
	if s == nil || s.book == nil || s.endpoints == nil || command.CommandID == "" || len(command.CommandID) > 512 || !validRunSetRef(command.SourceSet) {
		return out, errors.New("review: invalid run review capture command")
	}
	raw, err := json.Marshal(command)
	if err != nil {
		return out, err
	}
	requestDigest := digest(raw)
	if err = s.endpoints.ValidateEndpointReadTx(ctx, nil, endpoint); err != nil {
		return out, err
	}
	var found bool
	if err = s.book.with(func() (e error) {
		out, found, e = s.book.replayCapture(endpoint.PrincipalID, command, requestDigest)
		return
	}); found || err != nil {
		return out, err
	}
	if s.runCatalog == nil {
		return out, errors.New("review: complete run source-set authority is unavailable")
	}
	source, err := s.runCatalog.ResolveRunReviewSet(ctx, endpoint, command.SourceSet)
	if err != nil {
		return out, err
	}
	if err = validateRunSetSource(source, endpoint, command.SourceSet); err != nil {
		return out, err
	}
	captured, err := captureRunSet(ctx, source)
	if err != nil {
		return out, err
	}
	created := time.Now().UTC()
	origin := &seam.ReviewOrigin{Kind: "run_review_set", RunReviewSet: &seam.RunReviewSetOrigin{Operator: endpoint, Parent: source.Parent, SourceSet: source.Reference, CapturedAt: created}}
	proposal := Proposal{ID: seam.NewOpaqueID(), RunID: source.Reference.RunID, Origin: origin, RunSet: &captured,
		Intent: "Review job changes", State: "proposed", Revision: 1, CreatedAt: created}
	if err = s.validateEndpoint(ctx, endpoint); err != nil {
		return out, err
	}
	if err = s.revalidateRunSet(ctx, endpoint, source); err != nil {
		return out, err
	}
	err = s.book.with(func() error {
		var e error
		if out, found, e = s.book.replayCapture(endpoint.PrincipalID, command, requestDigest); e != nil || found {
			return e
		}
		s.book.addProposal(&proposalRow{Principal: string(endpoint.PrincipalID), RequestDigest: requestDigest, Identity: json.RawMessage("{}"),
			OriginKind: "run_review_set", Proposal: proposal})
		out = seam.RunReviewCaptureReply{CommandID: command.CommandID, Proposal: project(proposal)}
		receipt, e := json.Marshal(out)
		if e != nil {
			return e
		}
		s.book.addCapture(captureRow{Principal: string(endpoint.PrincipalID), Command: string(command.CommandID), RequestDigest: requestDigest,
			ProposalID: string(proposal.ID), Receipt: string(receipt), RunID: string(proposal.RunID)})
		return nil
	})
	if err == nil && !found {
		s.log.InfoContext(ctx, "review run set captured", "module", "review", "proposal_id", proposal.ID, "run_id", proposal.RunID,
			"source_set_id", source.Reference.SourceSetID, "source_set_digest", source.Reference.Digest, "digest", captured.Digest, "repositories", len(captured.Repositories))
	}
	return out, err
}

// validateEndpoint re-proves the operator endpoint with the review's verifier.
func (s *Store) validateEndpoint(ctx context.Context, endpoint seam.SurfaceEndpoint) error {
	return s.endpoints.ValidateEndpointTx(ctx, nil, endpoint)
}

func (b *book) replayCapture(principal seam.OpaqueID, command seam.RunReviewCaptureCommand, requestDigest string) (seam.RunReviewCaptureReply, bool, error) {
	var out seam.RunReviewCaptureReply
	row := b.capture(string(principal), string(command.CommandID))
	if row == nil {
		return out, false, nil
	}
	if row.RequestDigest != requestDigest {
		return out, true, errors.New("review: changed run capture command replay")
	}
	if json.Unmarshal([]byte(row.Receipt), &out) != nil || out.CommandID != command.CommandID || out.Proposal.ID != seam.OpaqueID(row.ProposalID) ||
		out.Proposal.Origin == nil || out.Proposal.Origin.Kind != "run_review_set" || out.Proposal.Origin.RunReviewSet == nil || out.Proposal.Origin.RunReviewSet.SourceSet != command.SourceSet {
		return out, true, errors.New("review: invalid retained run capture receipt")
	}
	out.Replayed = true
	return out, true, nil
}
