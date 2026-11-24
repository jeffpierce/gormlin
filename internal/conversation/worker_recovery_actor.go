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
	if durable.Kind != "local-gui" && durable.Kind != "work" {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_origin", "The accepted worker recovery origin is not an authorized host actor.")
	}
	if err := requireWorkerRecoveryFrame(ctx, inv.Actor.OperationID, inv.Call); err != nil {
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

func requireWorkerRecoveryFrame(ctx context.Context, operationID seam.OpaqueID, want seam.ToolCall) error {
	frames, err := joinOperationStreamFrames(ctx, operationID)
	if err != nil {
		return err
	}
	wantCanonical, err := seam.CanonicalWorkerRecoveryArguments(want.Arguments)
	if err != nil {
		return recoveryAuthError("worker_recovery_arguments", err.Error())
	}
	var found []string
	var foundName string
	for _, raw := range frames {
		if len(raw) > maxJournalPayload {
			return recoveryAuthError("worker_recovery_frame_bounds", "The durable worker recovery frame exceeds its read bound.")
		}
		var event seam.StreamEvent
		if json.Unmarshal(raw, &event) != nil || event.EventType != seam.StreamToolStarted {
			continue
		}
		var name string
		var args []byte
		consider := func(candidateName string, candidateArgs []byte) error {
			candidateName, canonical, err := canonicalWorkerRecoveryFrame(candidateName, candidateArgs)
			if err != nil {
				return nil // partial lifecycle payloads do not qualify a command
			}
			if name != "" && (name != candidateName || string(args) != string(canonical)) {
				return recoveryAuthError("worker_recovery_frame_conflict", "Contradictory complete worker recovery tool frames were retained.")
			}
			name, args = candidateName, canonical
			return nil
		}
		if event.Delta != nil {
			for _, block := range event.Delta.Blocks {
				if block.ToolCall != nil && block.ToolCall.ID == want.ID && len(block.ToolCall.Arguments) > 0 {
					if err := consider(block.ToolCall.Name, block.ToolCall.Arguments); err != nil {
						return err
					}
				}
			}
		}
		if event.ToolEvent != nil && event.ToolEvent.ToolCallID == want.ID {
			if err := consider(event.ToolEvent.Name, event.ToolEvent.Arguments); err != nil {
				return err
			}
		}
		if name == "" {
			continue
		}
		if name != want.Name {
			return recoveryAuthError("worker_recovery_frame_name", "The retained worker recovery tool name changed.")
		}
		if len(found) > 0 && string(args) != found[0] {
			return recoveryAuthError("worker_recovery_frame_conflict", "Contradictory complete worker recovery tool arguments were retained.")
		}
		foundName, found = name, append(found, string(args))
	}
	if foundName == "" || len(found) == 0 {
		return recoveryAuthError("worker_recovery_tool_missing", "The accepted operation has no complete durable worker recovery tool frame.")
	}
	if foundName != want.Name || found[0] != string(wantCanonical) {
		return recoveryAuthError("worker_recovery_frame_conflict", "The durable worker recovery frame does not match the accepted call.")
	}
	return nil
}

// The stream keeps the provider's dag.worker_* call. The family dispatcher
// gives its member the corresponding worker_recovery call and native action.
func canonicalWorkerRecoveryFrame(name string, args []byte) (string, []byte, error) {
	if name == "dag" {
		var fields map[string]json.RawMessage
		var action string
		if json.Unmarshal(args, &fields) == nil && json.Unmarshal(fields["action"], &action) == nil {
			switch action {
			case "worker_inspect_native", "worker_abandon_native", "worker_retry_native":
				fields["action"], _ = json.Marshal(action[len("worker_"):])
				args, _ = json.Marshal(fields)
				name = workerRecoveryToolName
			}
		}
	}
	canonical, err := seam.CanonicalWorkerRecoveryArguments(args)
	return name, canonical, err
}

func workerRecoveryAttachmentCommandID(inv seam.WorkerRecoveryInvocation) seam.OpaqueID {
	raw, _ := json.Marshal([]string{"gormlin.worker_recovery.attachment.v1", string(seam.WorkerRecoveryCommandID(inv))})
	sum := sha256.Sum256(raw)
	return seam.OpaqueID(hex.EncodeToString(sum[:]))
}

func recoveryAuthError(reason, message string) error {
	return catalogError(seam.CodeProtocolUnqualified, reason, message)
}

func validateRecoveryActionArguments(inv seam.WorkerRecoveryInvocation, action string, sourceOperationID seam.OpaqueID) error {
	r, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil || r.Action != action || r.OperationID != sourceOperationID {
		return recoveryAuthError("worker_recovery_command_mismatch", "The durable worker recovery command does not match its retained action.")
	}

	return nil
}

var _ interface {
	ValidateWorkerRecoveryInvocation(context.Context, seam.WorkerRecoveryInvocation, bool) (seam.SurfaceEndpoint, error)
} = (*Store)(nil)
