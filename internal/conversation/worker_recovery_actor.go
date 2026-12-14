package conversation

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const workerRecoveryToolName = "worker_recovery"

func (s *Store) ValidateWorkerRecoveryInvocation(ctx context.Context, inv seam.WorkerRecoveryInvocation, requireLive bool) (seam.SurfaceEndpoint, error) {
	if inv.Call.Name != workerRecoveryToolName || inv.Call.ID == "" || inv.Actor.ToolCallID != string(inv.Call.ID) {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_call", "The durable worker recovery tool call is not the accepted call.")
	}
	if _, err := seam.CanonicalWorkerRecoveryArguments(inv.Call.Arguments); err != nil {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_arguments", err.Error())
	}
	if err := validateLiveControlActor(inv.Actor); err != nil {
		return seam.SurfaceEndpoint{}, err
	}
	if inv.Actor.Endpoint != nil {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_actor_endpoint", "Worker recovery actor endpoint must come from accepted durable provenance.")
	}
	_, durable, err := readAcceptedDispatch(ctx, inv.Actor.OperationID)
	if err != nil {
		return seam.SurfaceEndpoint{}, err
	}
	if requireLive {
		dispatch, found, err := joinDispatchIntent(ctx, inv.Actor.OperationID)
		if err != nil {
			return seam.SurfaceEndpoint{}, err
		}
		if !found {
			return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_operation_missing", "The accepted worker recovery operation is unavailable.")
		}
		active, state := dispatch.Active, dispatch.State
		if !active || state == "completed" || state == "cancelled" || state == "failed" || state == "abandoned_unobserved" {
			return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_operation_inactive", "The accepted worker recovery operation is no longer active.")
		}
	}
	return durable.Endpoint, nil
}

func workerRecoveryAttachmentCommandID(inv seam.WorkerRecoveryInvocation) seam.OpaqueID {
	raw, _ := json.Marshal([]string{"gormlin.worker_recovery.attachment.v1", string(seam.WorkerRecoveryCommandID(inv))})
	sum := sha256.Sum256(raw)
	return seam.OpaqueID(hex.EncodeToString(sum[:]))
}

func recoveryAuthError(reason, message string) error {
	return catalogError(seam.CodeProtocolUnqualified, reason, message)
}

var _ interface {
	ValidateWorkerRecoveryInvocation(context.Context, seam.WorkerRecoveryInvocation, bool) (seam.SurfaceEndpoint, error)
} = (*Store)(nil)
