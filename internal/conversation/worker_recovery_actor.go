package conversation

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const workerRecoveryToolName = "worker_recovery"

func (s *Store) ValidateWorkerRecoveryInvocation(ctx context.Context, inv seam.WorkerRecoveryInvocation, requireLive bool) (seam.SurfaceEndpoint, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.SurfaceEndpoint{}, err
	}
	defer tx.Close()
	return validateWorkerRecoveryInvocationRead(ctx, tx, inv, requireLive)
}

func (s *Store) ValidateWorkerRecoveryInvocationTx(ctx context.Context, tx *ledger.WriteTx, inv seam.WorkerRecoveryInvocation, requireLive bool) (seam.SurfaceEndpoint, error) {
	return validateWorkerRecoveryInvocationRead(ctx, tx, inv, requireLive)
}

func validateWorkerRecoveryInvocationRead(ctx context.Context, q catalogReader, inv seam.WorkerRecoveryInvocation, requireLive bool) (seam.SurfaceEndpoint, error) {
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
	accepted, durable, err := readAcceptedDispatch(ctx, q, inv.Actor.OperationID)
	if err != nil {
		return seam.SurfaceEndpoint{}, err
	}
	actorOrigin := inv.Actor.Origin
	actorOrigin.Endpoint = durable.Endpoint
	if accepted.OperationID != inv.Actor.OperationID || accepted.StandingAgentID != inv.Actor.StandingAgentID ||
		accepted.ConfigRevision.String() != inv.Actor.ConfigRevision.String() || !reflect.DeepEqual(durable, actorOrigin) {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_provenance", "The worker recovery actor is not the accepted durable provenance.")
	}
	principal := durable.Endpoint.PrincipalID
	if principal == "" && durable.Work != nil {
		principal = durable.Work.Producer.PrincipalID
	}
	if durable.Kind != "local-gui" && durable.Kind != "work" {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_origin", "The accepted worker recovery origin is not an authorized host actor.")
	}
	if durable.Kind == "work" && (durable.Work == nil || durable.Work.WorkOriginID == "" || durable.Work.OriginOperationID == "" || durable.Work.InvocationID == "" || durable.Work.Producer.Kind == "" || durable.Work.Producer.ResourceID == "" || durable.Work.Producer.PrincipalID == "" || durable.Work.Producer.StandingAgentID == "" || durable.Work.Producer.ConversationID == "") {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_work_origin", "The accepted work recovery producer is incomplete.")
	}
	if principal == "" || principal != inv.Actor.PrincipalID {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_principal", "The worker recovery actor principal is not the accepted durable principal.")
	}
	if durable.Work != nil && durable.Work.Producer.PrincipalID != principal {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_work_principal", "The work producer and accepted endpoint principals disagree.")
	}
	if err := requireWorkerRecoveryFrame(ctx, q, inv.Actor.OperationID, inv.Call); err != nil {
		return seam.SurfaceEndpoint{}, err
	}
	if durable.Endpoint.EndpointID == "" || durable.Endpoint.Generation <= 0 || durable.Endpoint.PrincipalID == "" {
		return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_endpoint", "The accepted worker recovery endpoint is incomplete.")
	}
	if requireLive {
		if durable.Kind == "local-gui" {
			if _, err := validateAttachmentTx(ctx, q, durable.AttachmentCoordinate); err != nil {
				return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_actor_attachment", "The local GUI recovery actor attachment is unavailable.")
			}
		}
		if err := requireEndpointTx(ctx, q, durable.Endpoint); err != nil {
			return seam.SurfaceEndpoint{}, err
		}
		var active bool
		var state string
		if err := q.QueryRow(ctx, "SELECT active,state FROM dispatch_intents WHERE operation_id=?", string(inv.Actor.OperationID)).Scan(&active, &state); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_operation_missing", "The accepted worker recovery operation is unavailable.")
			}
			return seam.SurfaceEndpoint{}, err
		}
		if !active || state == "completed" || state == "cancelled" || state == "failed" || state == "abandoned_unknown" {
			return seam.SurfaceEndpoint{}, recoveryAuthError("worker_recovery_operation_inactive", "The accepted worker recovery operation is no longer active.")
		}
	}
	return durable.Endpoint, nil
}

func requireWorkerRecoveryFrame(ctx context.Context, q catalogReader, operationID seam.OpaqueID, want seam.ToolCall) error {
	rowsQ, ok := q.(catalogRowsReader)
	if !ok {
		return recoveryAuthError("worker_recovery_tool_reader", "The durable worker recovery tool reader is unavailable.")
	}
	rows, err := rowsQ.Query(ctx, `SELECT payload_json FROM conversation_frames WHERE operation_id=? AND schema_version=? ORDER BY conversation_sequence`, string(operationID), seam.SchemaStreamEvent)
	if err != nil {
		return err
	}
	defer rows.Close()
	wantCanonical, err := seam.CanonicalWorkerRecoveryArguments(want.Arguments)
	if err != nil {
		return recoveryAuthError("worker_recovery_arguments", err.Error())
	}
	var found []string
	var foundName string
	for rows.Next() {
		var raw []byte
		if err := rows.Scan(&raw); err != nil {
			return err
		}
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
			if candidateName == "" || len(candidateArgs) == 0 {
				return nil
			}
			if _, err := seam.CanonicalWorkerRecoveryArguments(candidateArgs); err != nil {
				return nil // partial lifecycle payloads do not qualify a command
			}
			if name != "" && (name != candidateName || !sameCanonicalRecoveryArgs(args, candidateArgs)) {
				return recoveryAuthError("worker_recovery_frame_conflict", "Contradictory complete worker recovery tool frames were retained.")
			}
			name, args = candidateName, candidateArgs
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
		canonical, canonErr := seam.CanonicalWorkerRecoveryArguments(args)
		if canonErr != nil {
			return recoveryAuthError("worker_recovery_frame_arguments", canonErr.Error())
		}
		if name != want.Name {
			return recoveryAuthError("worker_recovery_frame_name", "The retained worker recovery tool name changed.")
		}
		if len(found) > 0 && string(canonical) != found[0] {
			return recoveryAuthError("worker_recovery_frame_conflict", "Contradictory complete worker recovery tool arguments were retained.")
		}
		foundName, found = name, append(found, string(canonical))
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if foundName == "" || len(found) == 0 {
		return recoveryAuthError("worker_recovery_tool_missing", "The accepted operation has no complete durable worker recovery tool frame.")
	}
	if foundName != want.Name || found[0] != string(wantCanonical) {
		return recoveryAuthError("worker_recovery_frame_conflict", "The durable worker recovery frame does not match the accepted call.")
	}
	return nil
}

func sameCanonicalRecoveryArgs(a, b []byte) bool {
	ca, ea := seam.CanonicalWorkerRecoveryArguments(a)
	cb, eb := seam.CanonicalWorkerRecoveryArguments(b)
	return ea == nil && eb == nil && string(ca) == string(cb)
}

func workerRecoveryAttachmentCommandID(inv seam.WorkerRecoveryInvocation) seam.OpaqueID {
	raw, _ := json.Marshal([]string{"gormlin.worker_recovery.attachment.v1", string(seam.WorkerRecoveryCommandID(inv))})
	sum := sha256.Sum256(raw)
	return seam.OpaqueID(hex.EncodeToString(sum[:]))
}

func recoveryAuthError(reason, message string) error {
	return catalogError(seam.CodeProtocolUnqualified, reason, message)
}

func validateRecoverySourcePrincipal(ctx context.Context, q catalogReader, actor seam.LiveControlActor, sourceOperationID seam.OpaqueID) (seam.Accepted, seam.AcceptedOrigin, error) {
	accepted, origin, err := readAcceptedDispatch(ctx, q, sourceOperationID)
	if err != nil {
		return accepted, origin, err
	}
	principal := origin.Endpoint.PrincipalID
	if principal == "" && origin.Work != nil {
		principal = origin.Work.Producer.PrincipalID
	}
	if principal == "" || principal != actor.PrincipalID {
		return accepted, origin, recoveryAuthError("worker_recovery_source_principal", "The recovery source is outside the actor principal scope.")
	}
	return accepted, origin, nil
}

func validateRecoveryActionArguments(inv seam.WorkerRecoveryInvocation, action string, sourceOperationID, headID, observationID seam.OpaqueID, generation int, ack bool) error {
	r, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil || r.Action != action || r.OperationID != sourceOperationID {
		return recoveryAuthError("worker_recovery_command_mismatch", "The durable worker recovery command does not match its retained action.")
	}
	if action == "abandon_native" && (r.ExpectedHeadID != headID || r.ExpectedGeneration == nil || *r.ExpectedGeneration != generation || r.ObservationID != observationID || r.AcknowledgeUncertainty == nil || *r.AcknowledgeUncertainty != ack) {
		return recoveryAuthError("worker_recovery_command_mismatch", "The retained abandonment command coordinates changed.")
	}
	return nil
}

func validateRecoveryInspectCommand(inv seam.WorkerRecoveryInvocation, sourceOperationID seam.OpaqueID) error {
	r, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil || r.Action != "inspect_native" || r.OperationID != sourceOperationID {
		return recoveryAuthError("worker_recovery_command_mismatch", "The retained inspection command does not match its source operation.")
	}
	return nil
}

var _ interface {
	ValidateWorkerRecoveryInvocation(context.Context, seam.WorkerRecoveryInvocation, bool) (seam.SurfaceEndpoint, error)
} = (*Store)(nil)
