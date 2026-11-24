package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) AbandonNativeWorkerRecovery(ctx context.Context, inv seam.WorkerRecoveryInvocation) (seam.WorkerRecoveryReply, error) {
	var reply seam.WorkerRecoveryReply
	r, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil || r.Action != "abandon_native" {
		return reply, recoveryAuthError("worker_recovery_abandon_request", "The native abandonment request is incomplete or invalid.")
	}
	inv.Call.Arguments, err = seam.CanonicalWorkerRecoveryArguments(inv.Call.Arguments)
	if err != nil {
		return reply, err
	}
	endpoint, err := s.ValidateWorkerRecoveryInvocation(ctx, inv, false)
	if err != nil {
		return reply, err
	}
	request, _, err := s.nativeWorkerRecoveryTarget(ctx, inv, r, endpoint)
	if err != nil {
		return reply, err
	}
	cmd := seam.OrphanReleaseCommand{OrphanInspectRequest: request, CommandID: seam.WorkerRecoveryCommandID(inv)}
	released, err := s.AbandonNativeOrphan(ctx, cmd)
	if err != nil {
		return reply, err
	}
	return seam.WorkerRecoveryReply{Action: r.Action, Abandonment: &released}, nil
}

func (s *Store) QualifyWorkerRecoveryRetry(ctx context.Context, inv seam.WorkerRecoveryInvocation) (seam.DAGTaskCommand, error) {
	var command seam.DAGTaskCommand
	r, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil || r.Action != "retry_native" {
		return command, recoveryAuthError("worker_recovery_retry_request", "The native retry request is incomplete or invalid.")
	}
	endpoint, err := s.ValidateWorkerRecoveryInvocation(ctx, inv, false)
	if err != nil {
		return command, err
	}
	command = seam.DAGTaskCommand{CommandID: seam.WorkerRecoveryCommandID(inv), Action: "retry", RunID: r.RunID, TaskID: r.TaskID, Endpoint: endpoint, Recovery: &inv}
	return command, nil
}
