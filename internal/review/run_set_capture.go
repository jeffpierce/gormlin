package review

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) CaptureRunReview(ctx context.Context, endpoint seam.SurfaceEndpoint, command seam.RunReviewCaptureCommand) (seam.RunReviewCaptureReply, error) {
	var out seam.RunReviewCaptureReply
	if s == nil || s.ledger == nil || s.endpoints == nil || command.CommandID == "" || len(command.CommandID) > 512 || !validRunSetRef(command.SourceSet) {
		return out, errors.New("review: invalid run review capture command")
	}
	raw, err := json.Marshal(command)
	if err != nil {
		return out, err
	}
	requestDigest := digest(raw)
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return out, err
	}
	if err = s.endpoints.ValidateEndpointReadTx(ctx, read, endpoint); err == nil {
		var found bool
		out, found, err = replayRunCapture(ctx, read, endpoint.PrincipalID, command, requestDigest)
		if found || err != nil {
			read.Close()
			return out, err
		}
	}
	read.Close()
	if err != nil {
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
	encoded, err := json.Marshal(proposal)
	if err != nil {
		return out, err
	}
	projection, err := json.Marshal(project(proposal))
	if err != nil {
		return out, err
	}
	originRaw, err := json.Marshal(origin)
	if err != nil {
		return out, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = s.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
		return out, err
	}
	if replay, found, err := replayRunCapture(ctx, tx, endpoint.PrincipalID, command, requestDigest); err != nil || found {
		return replay, err
	}
	if err = s.revalidateRunSetTx(ctx, tx, endpoint, source); err != nil {
		return out, err
	}
	_, err = tx.Exec(ctx, `INSERT INTO review_proposals(proposal_id,principal_id,run_id,task_id,attempt_id,operation_id,tool_call_id,
	 request_digest,identity_json,intent,snapshot_json,state,revision,created_at,projection_json,origin_kind,origin_json)
	 VALUES(?,?,?,NULL,NULL,NULL,NULL,?,'{}',?,?,'proposed',1,?,?,'run_review_set',?)`, proposal.ID, endpoint.PrincipalID, proposal.RunID,
		requestDigest, proposal.Intent, string(encoded), created.Format(time.RFC3339Nano), string(projection), string(originRaw))
	if err != nil {
		return out, err
	}
	out = seam.RunReviewCaptureReply{CommandID: command.CommandID, Proposal: project(proposal)}
	receipt, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, `INSERT INTO review_run_capture_commands(principal_id,command_id,request_digest,proposal_id,receipt_json,created_at) VALUES(?,?,?,?,?,?)`,
		endpoint.PrincipalID, command.CommandID, requestDigest, proposal.ID, string(receipt), created.Format(time.RFC3339Nano)); err != nil {
		return out, err
	}
	if err = tx.Commit(); err == nil {
		s.log.InfoContext(ctx, "review run set captured", "module", "review", "proposal_id", proposal.ID, "run_id", proposal.RunID,
			"source_set_id", source.Reference.SourceSetID, "source_set_digest", source.Reference.Digest, "digest", captured.Digest, "repositories", len(captured.Repositories))
	}
	return out, err
}

func replayRunCapture(ctx context.Context, q feedbackQuery, principal seam.OpaqueID, command seam.RunReviewCaptureCommand, requestDigest string) (seam.RunReviewCaptureReply, bool, error) {
	var out seam.RunReviewCaptureReply
	var previous, raw, proposal string
	err := q.QueryRow(ctx, `SELECT request_digest,receipt_json,proposal_id FROM review_run_capture_commands WHERE principal_id=? AND command_id=?`, principal, command.CommandID).Scan(&previous, &raw, &proposal)
	if errors.Is(err, sql.ErrNoRows) {
		return out, false, nil
	}
	if err != nil {
		return out, false, err
	}
	if previous != requestDigest {
		return out, true, errors.New("review: changed run capture command replay")
	}
	if json.Unmarshal([]byte(raw), &out) != nil || out.CommandID != command.CommandID || out.Proposal.ID != seam.OpaqueID(proposal) ||
		out.Proposal.Origin == nil || out.Proposal.Origin.Kind != "run_review_set" || out.Proposal.Origin.RunReviewSet == nil || out.Proposal.Origin.RunReviewSet.SourceSet != command.SourceSet {
		return out, true, errors.New("review: invalid retained run capture receipt")
	}
	out.Replayed = true
	return out, true, nil
}
