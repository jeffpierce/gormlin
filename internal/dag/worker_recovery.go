package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type workerRecoveryAuthority interface {
	ValidateWorkerRecoveryInvocation(context.Context, seam.WorkerRecoveryInvocation, bool) (seam.SurfaceEndpoint, error)
	ValidateWorkerRecoveryInvocationTx(context.Context, *ledger.WriteTx, seam.WorkerRecoveryInvocation, bool) (seam.SurfaceEndpoint, error)
}

// qualifyRecoveryCommand proves the immutable actor and final tool arguments
// before replay. A stopped actor may replay its saved receipt, so this call
// deliberately uses the historical (requireLive=false) conversation guard.
func (s *Store) qualifyRecoveryCommand(ctx context.Context, cmd seam.DAGTaskCommand) (seam.SurfaceEndpoint, error) {
	if cmd.Recovery == nil {
		return seam.SurfaceEndpoint{}, nil
	}
	inv := *cmd.Recovery
	if inv.Call.Name != "worker_recovery" || inv.Call.ID == "" || inv.Actor.ToolCallID == "" || string(inv.Call.ID) != inv.Actor.ToolCallID {
		return seam.SurfaceEndpoint{}, invalid("recovery_tool", "The recovery invocation is not the accepted worker tool call.")
	}
	req, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil {
		return seam.SurfaceEndpoint{}, invalid("recovery_arguments", "The accepted recovery arguments are invalid.")
	}
	if req.Action != "retry_native" || req.AcknowledgeUnknownOutcome == nil {
		return seam.SurfaceEndpoint{}, invalid("recovery_action", "DAG recovery requires an explicitly acknowledged native retry.")
	}
	want := seam.DAGTaskCommand{
		Recovery:                  cmd.Recovery,
		CommandID:                 seam.WorkerRecoveryCommandID(inv),
		Action:                    "retry",
		RunID:                     req.RunID,
		TaskID:                    req.TaskID,
		ExpectedAttemptID:         req.ExpectedAttemptID,
		NativeAbandonReceiptID:    req.NativeAbandonReceiptID,
		ExpectedSourceOperationID: req.OperationID,
		AcknowledgeUnknownOutcome: *req.AcknowledgeUnknownOutcome,
	}
	if cmd.CommandID != want.CommandID || cmd.Action != want.Action || cmd.RunID != want.RunID || cmd.TaskID != want.TaskID || cmd.ExpectedAttemptID != want.ExpectedAttemptID || cmd.NativeAbandonReceiptID != want.NativeAbandonReceiptID || cmd.ExpectedSourceOperationID != want.ExpectedSourceOperationID || cmd.AcknowledgeUnknownOutcome != want.AcknowledgeUnknownOutcome {
		return seam.SurfaceEndpoint{}, conflict("recovery_command", "The DAG retry command does not match the accepted recovery arguments.")
	}
	authority, ok := any(s.conversations).(workerRecoveryAuthority)
	if !ok {
		return seam.SurfaceEndpoint{}, invalid("recovery_authority", "The conversation recovery authority is unavailable.")
	}
	endpoint, err := authority.ValidateWorkerRecoveryInvocation(ctx, inv, false)
	if err != nil {
		return seam.SurfaceEndpoint{}, err
	}
	if cmd.Endpoint != endpoint {
		return seam.SurfaceEndpoint{}, conflict("recovery_endpoint", "The DAG retry endpoint does not match durable recovery actor proof.")
	}
	return endpoint, nil
}

func (s *Store) validateRecoveryTx(ctx context.Context, tx *ledger.WriteTx, inv seam.WorkerRecoveryInvocation, requireLive bool) (seam.SurfaceEndpoint, error) {
	authority, ok := any(s.conversations).(workerRecoveryAuthority)
	if !ok {
		return seam.SurfaceEndpoint{}, invalid("recovery_authority", "The conversation recovery authority is unavailable.")
	}
	return authority.ValidateWorkerRecoveryInvocationTx(ctx, tx, inv, requireLive)
}

func controlDigest(cmd seam.DAGTaskCommand) (string, error) {
	if cmd.Recovery == nil {
		d, _, err := digest(struct {
			Endpoint seam.SurfaceEndpoint `json:"endpoint"`
			Command  seam.DAGTaskCommand  `json:"command"`
		}{cmd.Endpoint, cmd})
		return d, err
	}
	canonical, err := seam.CanonicalWorkerRecoveryArguments(cmd.Recovery.Call.Arguments)
	if err != nil {
		return "", err
	}
	recovery := *cmd.Recovery
	recovery.Call.Arguments = canonical
	d, _, err := digest(struct {
		Endpoint seam.SurfaceEndpoint           `json:"endpoint"`
		Command  seam.DAGTaskCommand            `json:"command"`
		Recovery *seam.WorkerRecoveryInvocation `json:"recovery"`
	}{cmd.Endpoint, cmd, &recovery})
	return d, err
}
