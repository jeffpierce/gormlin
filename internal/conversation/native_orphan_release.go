package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const nativeOrphanAction = "native-orphan-abandon"

// AbandonNativeOrphan locally abandons a native request whose owning host is
// confirmed dead. The remote result stays unknown. The fresh host observation
// made here is the evidence; the abandonment lasts as long as this process.
func (s *Store) AbandonNativeOrphan(ctx context.Context, cmd seam.OrphanReleaseCommand) (reply seam.NativeOrphanReleaseReply, err error) {
	defer func() {
		if err != nil {
			s.log.Warn("conversation.native_orphan.refused", "module", "conversation", "command_id", cmd.CommandID,
				"operation_id", cmd.OperationID, "conversation_id", cmd.ConversationID, "cause", err.Error())
		}
	}()
	if !boundedIdentity(string(cmd.CommandID), 512) {
		return reply, orphanHeld("command_missing", "A native abandonment command identity is required.")
	}
	if cmd.Recovery != nil {
		if err := validateNativeRecoveryAbandonCommand(ctx, s, cmd); err != nil {
			return reply, err
		}
	}
	if !cmd.AcknowledgeUncertainty {
		return reply, orphanHeld("uncertainty_not_acknowledged", "Acknowledge that the native remote result and external effects remain unknown.")
	}
	c, err := s.readOrphan(ctx, cmd.OrphanInspectRequest)
	if err != nil {
		return reply, err
	}
	if !c.native || !c.nativeValid || c.authority == nil {
		return reply, orphanHeld("native_candidate_invalid", "The retained request is not a qualified native abandonment candidate.")
	}
	if cmd.Recovery != nil {
		if _, err = s.ValidateWorkerRecoveryInvocationTx(ctx, nil, *cmd.Recovery, true); err != nil {
			return reply, err
		}
		if _, _, err = validateRecoverySourcePrincipal(ctx, nil, cmd.Recovery.Actor, cmd.OperationID); err != nil {
			return reply, err
		}
	}
	fresh := s.observeOwner(ctx, c)
	if fresh.State != "dead" {
		return reply, orphanHeld("fresh_owner_not_dead", "The original host is running or cannot be verified; the native request remains held.")
	}
	now := time.Now().UTC()
	base := seam.OrphanReleaseReply{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), OperationID: cmd.OperationID, ConversationID: cmd.ConversationID, HeadID: cmd.ExpectedHeadID, Generation: cmd.ExpectedGeneration, Outcome: "abandoned_unknown", RemoteOutcome: "unknown", CreatedAt: now, Message: "The local native owner is abandoned. The remote result and external effects remain unknown; the next explicit native message starts a fresh context from committed history."}
	reply = seam.NativeOrphanReleaseReply{Recovery: cmd.Recovery, OrphanReleaseReply: base, Context: seam.NativeAbandonContext{ReceiptID: base.ReceiptID, OperationID: base.OperationID, ConversationID: base.ConversationID, HeadID: base.HeadID, Generation: base.Generation, Authority: *c.authority, CredentialSource: c.decision.CredentialSource}}
	if err = abandonDispatch(ctx, cmd.OperationID, cmd.ExpectedHeadID, cmd.ExpectedGeneration, "native_local_owner_abandoned_remote_unknown"); err != nil {
		return reply, err
	}
	if !transitionProviderAttempt(cmd.OperationID, "abandoned_unknown") {
		return reply, orphanHeld("native_attempt_changed", "The native provider attempt changed before local abandonment.")
	}
	recordNativeAbandon(reply, cmd.OrphanInspectRequest)
	raw, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	frame := seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID}, OperationID: cmd.OperationID, SchemaVersion: seam.SchemaNativeOrphanAbandoned, EventKey: nativeOrphanAction + ":" + string(base.ReceiptID), Payload: raw, CreatedAt: now}
	if err = validateNativeOrphanFrameTx(ctx, nil, frame); err != nil {
		return reply, err
	}
	if _, err = appendCanonicalFrameTx(ctx, nil, frame, nil); err != nil {
		return reply, err
	}
	s.log.Info("conversation.native_orphan.abandoned", "module", "conversation", "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "receipt_id", base.ReceiptID, "head_advanced", false, "remote_outcome", "unknown")
	return reply, nil
}

func validateNativeRecoveryAbandonCommand(ctx context.Context, s *Store, cmd seam.OrphanReleaseCommand) error {
	if cmd.CommandID != seam.WorkerRecoveryCommandID(*cmd.Recovery) {
		return recoveryAuthError("worker_recovery_command_identity", "The abandonment command is not the accepted recovery tool command.")
	}
	endpoint, err := s.ValidateWorkerRecoveryInvocation(ctx, *cmd.Recovery, false)
	if err != nil {
		return err
	}
	if endpoint != cmd.Endpoint {
		return recoveryAuthError("worker_recovery_attachment_owner", "The recovery command endpoint does not match its saved attachment owner.")
	}
	return validateRecoveryActionArguments(*cmd.Recovery, "abandon_native", cmd.OperationID, cmd.ExpectedHeadID, cmd.ObservationID, cmd.ExpectedGeneration, cmd.AcknowledgeUncertainty)
}

var _ seam.NativeOrphanRecovery = (*Store)(nil)
