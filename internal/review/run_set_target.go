package review

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) proposedTargetTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand) (Proposal, error) {
	return s.reviewTargetTx(ctx, tx, endpoint, command, false)
}

func (s *Store) reviewTargetTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, command seam.ReviewCommand, retry bool) (Proposal, error) {
	var encoded, state, currentAttempt, originKind, originRaw string
	var revision int64
	err := tx.QueryRow(ctx, `SELECT p.snapshot_json,p.state,p.revision,COALESCE(t.current_attempt_id,''),p.origin_kind,p.origin_json
	 FROM review_proposals p LEFT JOIN dag_tasks t ON t.task_id=p.task_id AND t.run_id=p.run_id
	 WHERE p.proposal_id=? AND p.principal_id=?`, command.ProposalID, endpoint.PrincipalID).
		Scan(&encoded, &state, &revision, &currentAttempt, &originKind, &originRaw)
	if err != nil {
		return Proposal{}, err
	}
	proposal, err := decodeProposal(encoded)
	if err != nil {
		return proposal, err
	}
	allowed := state == "proposed" || (retry && proposal.RunSet != nil && (state == "partially_landed" || state == "failed" || state == "uncertain"))
	if revision != command.Revision || proposal.reviewDigest() != command.Digest || !allowed {
		return proposal, errors.New("review: target is stale or no longer proposed")
	}
	proposal.State, proposal.Revision = state, revision
	if retry && proposal.RunSet != nil {
		var active int
		if err := tx.QueryRow(ctx, `SELECT count(*) FROM review_actions WHERE proposal_id=? AND action!='request_changes' AND state IN('queued','running','ref_pending','reconciling','repairing_index','repairing_revert')`, proposal.ID).Scan(&active); err != nil {
			return proposal, err
		}
		if active != 0 {
			return proposal, errors.New("review: an admitted effect or reconciliation is still active")
		}
	}
	if proposal.RunSet == nil {
		if originKind != "worker_proposal" || currentAttempt != string(proposal.AttemptID) {
			return proposal, errors.New("review: proposing worker attempt changed")
		}
		return proposal, nil
	}
	var origin seam.ReviewOrigin
	if originKind != "run_review_set" || json.Unmarshal([]byte(originRaw), &origin) != nil {
		return proposal, errors.New("review: aggregate origin receipt is invalid")
	}
	actual, _ := json.Marshal(proposal.Origin)
	expected, _ := json.Marshal(origin)
	if string(actual) != string(expected) || s.runCatalog == nil {
		return proposal, errors.New("review: aggregate origin authority is unavailable or inconsistent")
	}
	return proposal, s.revalidateRunSetTx(ctx, tx, endpoint, proposal.RunSet.Source)
}

func reviewEditorPath(proposal Proposal, location, path string) (string, error) {
	snapshot := proposal.Snapshot
	if proposal.RunSet != nil {
		found := false
		for _, repository := range proposal.RunSet.Repositories {
			if repository.LocationID == location {
				snapshot, found = repository.Snapshot, true
				break
			}
		}
		if !found {
			return "", errors.New("review: editor target needs its exact captured repository/location")
		}
	} else if location != "" {
		return "", errors.New("review: worker proposal has no aggregate location selector")
	}
	if path == "" {
		return snapshot.Repository, nil
	}
	for _, file := range snapshot.Files {
		if file.Path == path {
			if _, err := literalPath(snapshot.Repository, path); err != nil {
				return "", err
			}
			return filepath.Join(snapshot.Repository, filepath.FromSlash(path)), nil
		}
	}
	return "", errors.New("review: editor file is not in the retained manifest")
}
