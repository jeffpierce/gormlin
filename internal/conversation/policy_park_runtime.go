package conversation

import (
	"context"
	"fmt"
	"strconv"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadPolicyParkRuntime reacquires the runtime sources of one claimed hold.
// Settings, working turns and the stream cursor belong to other groups and are
// read through join_needs_conv_policy.go.
func (s *Store) ReadPolicyParkRuntime(ctx context.Context, operationID, parkID, streamID seam.OpaqueID) (seam.PolicyParkRuntime, error) {
	var out seam.PolicyParkRuntime
	if s == nil || !s.policyParksEnabled || operationID == "" || parkID == "" || streamID == "" || s.currentEndpoint == nil {
		return out, journalError(seam.CodeProtocolUnqualified, "policy_park_runtime_identity", "A policy park, stream identity, and current executor are required.")
	}
	policyHolds.mu.Lock()
	h := policyHolds.holds[parkID]
	var accepted *seam.Accepted
	var checkpoint seam.PolicyParkCheckpoint
	var state string
	if h != nil && h.operation == operationID {
		accepted, checkpoint, state = h.accepted, h.checkpoint, h.state
	}
	policyHolds.mu.Unlock()
	if accepted == nil {
		return out, policyParkMalformed("runtime_park_source_missing", nil)
	}
	if state == "resuming" {
		return out, unsafePolicyParkClaim("policy_park_resuming", "The pending boundary may already have consumed its one-shot grant; reconcile its actual attempt before retrying.")
	}
	if checkpoint.OperationID != operationID || checkpoint.PendingAttemptID != parkID {
		return out, policyParkMalformed("runtime_checkpoint_source_mismatch", nil)
	}
	revision, err := acceptedConfigRevision(accepted.ConfigRevision)
	if err != nil {
		return out, policyParkMalformed("runtime_config_revision_invalid", err)
	}
	return s.policyParkRuntimeSources(ctx, operationID, streamID, revision, checkpoint)
}

func acceptedConfigRevision(revision seam.ConfigRevision) (uint64, error) {
	if revision.IsZero() {
		return 0, fmt.Errorf("accepted config revision is absent")
	}
	n, err := strconv.ParseUint(revision.String(), 10, 64)
	if err != nil || n == 0 {
		return 0, fmt.Errorf("accepted config revision is not a positive integer")
	}
	return n, nil
}
