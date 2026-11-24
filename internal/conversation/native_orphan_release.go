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
			refusalLog(s.log, err, "conversation.native_orphan.refused", "module", "conversation", "command_id", cmd.CommandID,
				"operation_id", cmd.OperationID, "conversation_id", cmd.ConversationID, "cause", err.Error())
		}
	}()
	claim, err := reserveOwnedCommand(commandOwnerNative, cmd.CommandID, orphanCommandReservationIdentity(cmd))
	if err != nil {
		return reply, err
	}
	completed := false
	defer func() { claim.finish(completed) }()
	if claim.existing {
		live.mu.Lock()
		var saved seam.NativeOrphanReleaseReply
		var metadata nativeAbandonRequest
		found := false
		for operation, record := range live.abandoned {
			if record.CommandID == cmd.CommandID {
				saved, metadata, found = record, abandonedRequests[operation], true
				break
			}
		}
		live.mu.Unlock()
		if !found || !metadata.qualified || !metadata.complete {
			return reply, orphanHeld("native_command_uncertain", "The prior abandonment cannot be qualified as complete; inspect the original operation.")
		}
		if metadata.digest != claim.digest {
			return reply, admissionConflict("native_command_changed", "This abandonment command belongs to a different request.")
		}
		completed = true
		return saved, nil
	}
	if cmd.Recovery != nil {
		if err := validateRecoveryActionArguments(*cmd.Recovery, "abandon_native", cmd.OperationID, cmd.ExpectedHeadID, cmd.ObservationID, cmd.ExpectedGeneration, cmd.AcknowledgeUncertainty); err != nil {
			return reply, err
		}
	}
	if cmd.Recovery != nil && !cmd.AcknowledgeUncertainty {
		return reply, orphanHeld("uncertainty_not_acknowledged", "Acknowledge that the native remote result and external effects remain unknown.")
	}
	c, err := loadOrphanTarget(ctx, &cmd.OrphanInspectRequest, cmd.Recovery == nil)
	if err != nil {
		return reply, err
	}
	if !c.native || !c.nativeValid || c.authority == nil {
		return reply, orphanHeld("native_candidate_invalid", "The retained request is not a qualified native abandonment candidate.")
	}
	if cmd.Recovery != nil {
		if _, err = s.ValidateWorkerRecoveryInvocation(ctx, *cmd.Recovery, true); err != nil {
			return reply, err
		}
	}
	fresh := s.observeOwner(ctx, c)
	if fresh.State != "dead" {
		return reply, orphanHeld("fresh_owner_not_dead", "The original host is running or cannot be verified; the native request remains held.")
	}
	now := time.Now().UTC()
	base := seam.OrphanReleaseReply{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), OperationID: cmd.OperationID, ConversationID: cmd.ConversationID, HeadID: cmd.ExpectedHeadID, Generation: cmd.ExpectedGeneration, Outcome: "abandoned_unobserved", RemoteOutcome: "unobserved", CreatedAt: now, Message: "The local native owner is abandoned. The remote result and external effects remain unknown; the next explicit native message starts a fresh context from committed history."}
	reply = seam.NativeOrphanReleaseReply{Recovery: cmd.Recovery, OrphanReleaseReply: base, Context: seam.NativeAbandonContext{ReceiptID: base.ReceiptID, OperationID: base.OperationID, ConversationID: base.ConversationID, HeadID: base.HeadID, Generation: base.Generation, Authority: *c.authority, CredentialSource: c.decision.CredentialSource}}
	claim.markPossibleEffect()
	if err = abandonDispatch(ctx, cmd.OperationID, cmd.ExpectedHeadID, cmd.ExpectedGeneration, "native_local_owner_abandoned_remote_unobserved"); err != nil {
		return reply, err
	}
	if !transitionProviderAttempt(cmd.OperationID, "abandoned_unobserved") {
		return reply, orphanHeld("native_attempt_changed", "The native provider attempt changed before local abandonment.")
	}
	recordNativeAbandon(reply, cmd.OrphanInspectRequest, claim.digest)
	raw, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	frame := seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID}, OperationID: cmd.OperationID, SchemaVersion: seam.SchemaNativeOrphanAbandoned, EventKey: nativeOrphanAction + ":" + string(base.ReceiptID), Payload: raw, CreatedAt: now}
	if _, err = appendCanonicalFrame(ctx, frame, nil); err != nil {
		return reply, err
	}
	live.mu.Lock()
	metadata := abandonedRequests[reply.OperationID]
	metadata.complete = true
	abandonedRequests[reply.OperationID] = metadata
	live.mu.Unlock()
	completed = true
	s.log.Info("conversation.native_orphan.abandoned", "module", "conversation", "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "receipt_id", base.ReceiptID, "head_advanced", false, "remote_outcome", "unobserved")
	return reply, nil
}

var _ seam.NativeOrphanRecovery = (*Store)(nil)
