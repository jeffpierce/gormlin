package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// QualifyPolicyProviderRuntime checks a newly leased candidate before the host
// adopts it. Admission repeats qualification inside its writer before consent
// is consumed. Neither check performs provider I/O or changes original settings.
func (s *Store) QualifyPolicyProviderRuntime(ctx context.Context, actual seam.UsageAttribution, revision seam.ConfigRevision, home seam.NativeHomeAffinity) error {
	if s == nil || s.ledger == nil || !s.policyParksEnabled {
		return policyParkMalformed("policy_runtime_qualifier_unavailable", nil)
	}
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return err
	}
	defer tx.Close()
	if err = s.requireCurrentPolicyExecutorTx(ctx, tx, actual.OperationID); err != nil {
		return err
	}
	accepted, origin, err := readAcceptedDispatch(ctx, tx, actual.OperationID)
	if err != nil {
		return err
	}
	if s.currentEndpoint == nil {
		return policyParkMalformed("policy_runtime_executor_missing", nil)
	}
	if err = requirePolicyExecutionEndpointTx(ctx, tx, actual.OperationID, origin.Endpoint, *s.currentEndpoint); err != nil {
		return err
	}
	return config.QualifyPolicyProviderContinuation(ctx, tx, accepted, actual, revision, home)
}
