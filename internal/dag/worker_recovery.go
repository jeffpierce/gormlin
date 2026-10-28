package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type workerRecoveryAuthority interface {
	ValidateWorkerRecoveryInvocation(context.Context, seam.WorkerRecoveryInvocation, bool) (seam.SurfaceEndpoint, error)
	ValidateWorkerRecoveryInvocationTx(context.Context, seam.WorkerRecoveryInvocation, bool) (seam.SurfaceEndpoint, error)
}

// qualifyRecoveryCommand rejects a recovery invocation that is not a native
// retry with an explicit unknown-outcome acknowledgement.
func qualifyRecoveryCommand(cmd seam.DAGTaskCommand) error {
	if cmd.Recovery == nil {
		return nil
	}
	inv := *cmd.Recovery
	if inv.Call.Name != "worker_recovery" {
		return invalid("recovery_tool", "The recovery invocation is not the worker_recovery tool call.")
	}
	req, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil {
		return invalid("recovery_arguments", "The recovery arguments are invalid: "+err.Error())
	}
	if req.Action != "retry_native" || req.AcknowledgeUnknownOutcome == nil {
		return invalid("recovery_action", "DAG recovery requires an explicitly acknowledged native retry.")
	}
	return nil
}

func (s *Store) validateRecovery(ctx context.Context, inv seam.WorkerRecoveryInvocation, requireLive bool) (seam.SurfaceEndpoint, error) {
	authority, ok := any(s.conversations).(workerRecoveryAuthority)
	if !ok {
		return seam.SurfaceEndpoint{}, invalid("recovery_authority", "The conversation recovery authority is unavailable.")
	}
	return authority.ValidateWorkerRecoveryInvocationTx(ctx, inv, requireLive)
}
