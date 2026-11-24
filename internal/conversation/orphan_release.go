package conversation

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const orphanReleaseAction = "orphan-release"

func (s *Store) ReleaseOrphan(ctx context.Context, cmd seam.OrphanReleaseCommand) (reply seam.OrphanReleaseReply, err error) {
	defer func() {
		if err != nil {
			refusalLog(s.log, err, "conversation.orphan.release_refused", "module", "conversation", "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "conversation_id", cmd.ConversationID, "observation_id", cmd.ObservationID, "cause", err)
		}
	}()
	claim, err := reserveOwnedCommand(commandOwnerOrphan, cmd.CommandID, orphanCommandReservationIdentity(cmd))
	if err != nil {
		return reply, err
	}
	completed := false
	defer func() { claim.finish(completed) }()
	if claim.existing {
		orphanMem.mu.Lock()
		saved, ok := orphanMem.releases[cmd.CommandID]
		orphanMem.mu.Unlock()
		if !ok || !saved.RequestQualified || !saved.Complete {
			return reply, orphanHeld("orphan_command_uncertain", "The prior release cannot be qualified as complete; inspect the original operation.")
		}
		if saved.RequestDigest != claim.digest {
			return reply, admissionConflict("orphan_command_changed", "This release command belongs to a different request.")
		}
		completed = true
		return saved.Reply, nil
	}
	if cmd.Recovery != nil && !cmd.AcknowledgeUncertainty {
		return reply, orphanHeld("uncertainty_not_acknowledged", "Acknowledge that the remote result and external effects may remain unknown before releasing this hold.")
	}
	c, err := loadOrphanTarget(ctx, &cmd.OrphanInspectRequest, cmd.Recovery == nil)
	if err != nil {
		return reply, err
	}
	if !c.ordinary {
		return reply, orphanHeld("native_recovery_required", "This action supports ordinary requests only. Use provider recovery for native requests.")
	}
	fresh := s.observeOwner(ctx, c)
	observation, err := saveOrphanObservation(ctx, cmd.OrphanInspectRequest, c, fresh, "release_recheck")
	if err != nil {
		return reply, err
	}
	if !observation.ReleaseAllowed {
		return reply, orphanHeld("fresh_owner_not_dead", "The original host is running or cannot be verified. Its request remains held.")
	}
	reply = seam.OrphanReleaseReply{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), OperationID: cmd.OperationID, ConversationID: cmd.ConversationID, HeadID: cmd.ExpectedHeadID, Generation: cmd.ExpectedGeneration, Outcome: "released_unobserved", RemoteOutcome: "unobserved", CreatedAt: time.Now().UTC(), Message: "The local hold is released. The saved request and partial response remain here; the remote result and external effects are still unknown. Your next message starts from the unchanged saved conversation."}
	raw, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	// The release is recorded first because the release frame is only accepted
	// for a release this process holds (orphan_release.go).
	claim.markPossibleEffect()
	orphanMem.mu.Lock()
	orphanMem.releases[cmd.CommandID] = orphanReleaseRecord{CommandID: cmd.CommandID, SourceOperationID: cmd.OperationID,
		PriorObservationID: cmd.ObservationID, FreshObservationID: observation.ObservationID, Raw: string(raw), Reply: reply,
		RequestDigest: claim.digest, RequestQualified: true}
	orphanMem.mu.Unlock()
	forget := func() {
		orphanMem.mu.Lock()
		delete(orphanMem.releases, cmd.CommandID)
		orphanMem.mu.Unlock()
	}
	// The release frame goes first: once the dispatch is abandoned the
	// original-dispatch guard refuses further frames of the operation.
	if _, err = appendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID}, OperationID: cmd.OperationID, SchemaVersion: seam.SchemaOrphanReleased, EventKey: orphanReleaseAction + ":" + string(reply.ReceiptID), Payload: raw, CreatedAt: reply.CreatedAt}); err != nil {
		forget()
		s.log.Error("conversation.orphan.release_frame_failed", "module", "conversation", "operation_id", cmd.OperationID, "receipt_id", reply.ReceiptID, "cause", err.Error())
		return seam.OrphanReleaseReply{}, err
	}
	if err = joinAbandonDispatch(ctx, cmd.OperationID, cmd.ExpectedHeadID, cmd.ExpectedGeneration, reply.CreatedAt); err != nil {
		s.log.Error("conversation.orphan.release_abandon_failed", "module", "conversation", "operation_id", cmd.OperationID, "receipt_id", reply.ReceiptID, "cause", err.Error())
		return seam.OrphanReleaseReply{}, err
	}
	orphanMem.mu.Lock()
	saved := orphanMem.releases[cmd.CommandID]
	saved.Complete = true
	orphanMem.releases[cmd.CommandID] = saved
	orphanMem.mu.Unlock()
	completed = true
	s.log.Info("conversation.orphan.released", "module", "conversation", "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "action_operation_id", reply.ActionOperationID, "receipt_id", reply.ReceiptID, "conversation_id", cmd.ConversationID, "head_id", cmd.ExpectedHeadID, "generation", cmd.ExpectedGeneration, "prior_observation_id", cmd.ObservationID, "fresh_observation_id", observation.ObservationID, "remote_outcome", "unobserved", "head_advanced", false)
	return reply, nil
}
