package conversation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The claim is execution ownership only. Original accepted origin/owner remain
// immutable and continue qualifying all provenance and historical rulings.
func requirePolicyExecutionEndpointTx(ctx context.Context, q policyParkQueryer, operationID seam.OpaqueID, original, current seam.SurfaceEndpoint) error {
	actual, claimed, err := policyExecutionEndpointTx(ctx, q, operationID)
	if err != nil {
		return err
	}
	if !claimed {
		actual = original
	}
	if actual != current || actual.PrincipalID != original.PrincipalID {
		return catalogError(seam.CodeAttachmentStale, "policy_execution_endpoint_changed", "The pending conversation has a different current executor.")
	}
	reader, ok := q.(catalogReader)
	if !ok {
		return policyParkMalformed("policy_execution_endpoint_reader", nil)
	}
	return requireEndpointTx(ctx, reader, current)
}

func policyExecutionEndpointTx(ctx context.Context, q policyParkQueryer, operationID seam.OpaqueID) (seam.SurfaceEndpoint, bool, error) {
	var zero seam.SurfaceEndpoint
	var name string
	err := q.QueryRow(ctx, `SELECT name FROM ledger_migrations WHERE version=105`).Scan(&name)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, false, nil // Explicit legacy schema; no claim is invented.
	}
	if err != nil {
		return zero, false, err
	}
	if name != "conversation-policy-rulings" {
		return zero, false, policyParkMalformed("policy_execution_schema_mismatch", nil)
	}
	var id, raw string
	var revision int64
	err = q.QueryRow(ctx, `SELECT claim_id,endpoint_json,revision FROM conversation_policy_claims WHERE operation_id=?`, string(operationID)).Scan(&id, &raw, &revision)
	if errors.Is(err, sql.ErrNoRows) {
		return zero, false, nil
	}
	if err != nil {
		return zero, false, err
	}
	var endpoint seam.SurfaceEndpoint
	if id == "" || revision < 1 || json.Unmarshal([]byte(raw), &endpoint) != nil || endpoint.PrincipalID == "" || endpoint.EndpointID == "" || endpoint.Generation <= 0 {
		return zero, false, policyParkMalformed("policy_execution_claim_invalid", nil)
	}
	return endpoint, true, nil
}

func (s *Store) requireCurrentPolicyExecutorTx(ctx context.Context, q policyParkQueryer, operationID seam.OpaqueID) error {
	endpoint, claimed, err := policyExecutionEndpointTx(ctx, q, operationID)
	if err != nil || !claimed {
		return err
	}
	if s.currentEndpoint == nil {
		return policyParkMalformed("policy_current_executor_missing", nil)
	}
	return requirePolicyExecutionEndpointTx(ctx, q, operationID, endpoint, *s.currentEndpoint)
}
