package conversation

import (
	"context"
	"database/sql"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ClaimPolicyPark returns the original accepted request and private checkpoint
// to its current executor, or transfers ownership after an exact dead-owner
// observation. It never retries provider work itself.
func (s *Store) ClaimPolicyPark(ctx context.Context, operationID, parkID seam.OpaqueID) (seam.PolicyParkContinuation, error) {
	var zero seam.PolicyParkContinuation
	if s == nil || s.ledger == nil || !s.policyParksEnabled || operationID == "" || parkID == "" ||
		s.currentEndpoint == nil || !validPolicyExecutorEndpoint(*s.currentEndpoint) {
		return zero, journalError(seam.CodeProtocolUnqualified, "policy_park_claim_identity", "A migrated policy park and current executor endpoint are required.")
	}
	current := *s.currentEndpoint
	read, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return zero, err
	}
	snapshot, err := readPolicyParkClaimSnapshot(ctx, read, operationID, parkID, current)
	if closeErr := read.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return zero, err
	}
	if snapshot.parkState == "resuming" {
		return zero, unsafePolicyParkClaim("policy_park_resuming", "The pending boundary may already have consumed its one-shot grant; reconcile its actual attempt before retrying.")
	}
	if policyClaimSameExecutor(snapshot) {
		return snapshot.continuation, nil
	}
	if !snapshot.priorProcessKnown {
		return zero, orphanHeld("policy_park_executor_identity_unknown", "The prior policy park executor cannot be identified as stopped; the work remains held.")
	}
	observation := s.observeOwner(ctx, orphanCandidate{owner: snapshot.priorEndpoint,
		identity: snapshot.priorProcess, identityKnown: true, ordinary: true})
	if observation.State != "dead" {
		cause := "policy_park_executor_unknown"
		message := "The prior policy park executor cannot be verified as stopped; the work remains held."
		if observation.State == "alive" {
			cause = "policy_park_executor_alive"
			message = "The prior policy park executor is still running; the work remains held."
		}
		return zero, orphanHeld(cause, message)
	}

	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return zero, err
	}
	defer tx.Rollback()
	currentSnapshot, err := readPolicyParkClaimSnapshot(ctx, tx, operationID, parkID, current)
	if err != nil {
		return zero, err
	}
	if currentSnapshot.parkState == "resuming" {
		return zero, unsafePolicyParkClaim("policy_park_resuming", "The pending boundary may already have consumed its one-shot grant; reconcile its actual attempt before retrying.")
	}
	if !samePolicyParkClaimSource(snapshot, currentSnapshot) {
		return zero, journalError(seam.CodeConversationActionConflict, "policy_park_claim_source_changed", "The pending conversation changed while its previous executor was being checked.")
	}
	if policyClaimSameExecutor(currentSnapshot) {
		return currentSnapshot.continuation, nil
	}
	if currentSnapshot.priorProcess != snapshot.priorProcess || !currentSnapshot.priorProcessKnown ||
		currentSnapshot.priorEndpoint != snapshot.priorEndpoint {
		return zero, journalError(seam.CodeConversationActionConflict, "policy_park_claim_owner_changed", "The previous policy park executor changed during owner verification.")
	}
	claimID := seam.NewOpaqueID()
	revision := currentSnapshot.priorRevision + 1
	endpointRaw, err := marshalPolicyClaimEndpoint(current)
	if err != nil {
		return zero, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if currentSnapshot.priorClaimID == "" {
		_, err = tx.Exec(ctx, `INSERT INTO conversation_policy_claims(operation_id,claim_id,endpoint_json,revision,claimed_at) VALUES(?,?,?,?,?)`,
			string(operationID), string(claimID), endpointRaw, revision, now)
	} else {
		var result sql.Result
		result, err = tx.Exec(ctx, `UPDATE conversation_policy_claims SET claim_id=?,endpoint_json=?,revision=?,claimed_at=?
			WHERE operation_id=? AND claim_id=? AND endpoint_json=? AND revision=?`,
			string(claimID), endpointRaw, revision, now, string(operationID), string(currentSnapshot.priorClaimID),
			currentSnapshot.priorEndpointRaw, currentSnapshot.priorRevision)
		if err == nil {
			err = requireOnePolicyClaimUpdate(result)
		}
	}
	if err != nil {
		return zero, err
	}
	if err = tx.Commit(); err != nil {
		return zero, err
	}
	continuation := currentSnapshot.continuation
	continuation.ClaimID, continuation.ClaimEndpoint = claimID, current
	s.log.Info("conversation.policy_park.claimed", "module", "conversation", "receipt", true,
		"operation_id", operationID, "park_id", parkID, "claim_id", claimID,
		"endpoint_id", current.EndpointID, "endpoint_generation", current.Generation,
		"revision", revision, "prior_owner_state", observation.State)
	return continuation, nil
}

func unsafePolicyParkClaim(cause, message string) error {
	return seam.TypedError{Code: seam.CodeUnsafeRetry, Phase: seam.PhaseValidation,
		Retryability: seam.RetryReconcileFirst, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionReconcileBeforeRetry, Presentation: seam.PresentationOperatorAttention,
		Message: message, UnderlyingCause: seam.UnderlyingCause{Source: "conversation.policy_park", Type: cause}}
}
