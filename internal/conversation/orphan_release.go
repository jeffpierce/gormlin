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
			s.log.Warn("conversation.orphan.release_refused", "module", "conversation", "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "conversation_id", cmd.ConversationID, "observation_id", cmd.ObservationID, "cause", err)
		}
	}()
	if cmd.CommandID == "" {
		return reply, orphanHeld("command_missing", "A release command identity is required.")
	}
	// A request this process already released stays released: the dispatch is
	// no longer active, so the answer is the release that did it.
	if prior, ok := orphanReleaseForSource(cmd.OperationID); ok && prior.Reply.HeadID == cmd.ExpectedHeadID && prior.Reply.Generation == cmd.ExpectedGeneration {
		s.log.Info("conversation.orphan.release_already_done", "module", "conversation", "operation_id", cmd.OperationID, "receipt_id", prior.Reply.ReceiptID)
		return prior.Reply, nil
	}
	if !cmd.AcknowledgeUncertainty {
		return reply, orphanHeld("uncertainty_not_acknowledged", "Acknowledge that the remote result and external effects may remain unknown before releasing this hold.")
	}
	c, err := s.readOrphan(ctx, cmd.OrphanInspectRequest)
	if err != nil {
		return reply, err
	}
	if !c.ordinary {
		return reply, orphanHeld("native_recovery_required", "This action supports ordinary requests only. Use provider recovery for native requests.")
	}
	if err = matchingDeadObservation(cmd, c); err != nil {
		return reply, err
	}
	fresh := s.observeOwner(ctx, c)
	current, err := loadOrphanTx(ctx, cmd.OrphanInspectRequest)
	if err != nil {
		return reply, err
	}
	if !sameOrphanCandidate(current, c) {
		return reply, orphanHeld("owner_changed", "The retained owner changed before release.")
	}
	observation, err := saveOrphanObservationTx(ctx, cmd.OrphanInspectRequest, c, fresh, "release_recheck")
	if err != nil {
		return reply, err
	}
	if !observation.ReleaseAllowed {
		return reply, orphanHeld("fresh_owner_not_dead", "The original host is running or cannot be verified. Its request remains held.")
	}
	reply = seam.OrphanReleaseReply{CommandID: cmd.CommandID, ReceiptID: seam.NewOpaqueID(), ActionOperationID: seam.NewOpaqueID(), OperationID: cmd.OperationID, ConversationID: cmd.ConversationID, HeadID: cmd.ExpectedHeadID, Generation: cmd.ExpectedGeneration, Outcome: "released_uncertain", RemoteOutcome: "unknown", CreatedAt: time.Now().UTC(), Message: "The local hold is released. The saved request and partial response remain here; the remote result and external effects are still unknown. Your next message starts from the unchanged saved conversation."}
	raw, err := json.Marshal(reply)
	if err != nil {
		return reply, err
	}
	// The release is recorded first because the release frame is only accepted
	// for a release this process holds (validateOrphanReleaseFrameTx).
	orphanMem.mu.Lock()
	orphanMem.releases[cmd.CommandID] = orphanReleaseRecord{CommandID: cmd.CommandID, SourceOperationID: cmd.OperationID,
		PriorObservationID: cmd.ObservationID, FreshObservationID: observation.ObservationID, Raw: string(raw), Reply: reply}
	orphanMem.mu.Unlock()
	forget := func() {
		orphanMem.mu.Lock()
		delete(orphanMem.releases, cmd.CommandID)
		orphanMem.mu.Unlock()
	}
	// The release frame goes first: once the dispatch is abandoned the
	// original-dispatch guard refuses further frames of the operation.
	if _, err = appendFrameTx(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: cmd.ConversationID}, OperationID: cmd.OperationID, SchemaVersion: seam.SchemaOrphanReleased, EventKey: orphanReleaseAction + ":" + string(reply.ReceiptID), Payload: raw, CreatedAt: reply.CreatedAt}); err != nil {
		forget()
		s.log.Error("conversation.orphan.release_frame_failed", "module", "conversation", "operation_id", cmd.OperationID, "receipt_id", reply.ReceiptID, "cause", err.Error())
		return seam.OrphanReleaseReply{}, err
	}
	if err = joinAbandonDispatch(ctx, cmd.OperationID, cmd.ExpectedHeadID, cmd.ExpectedGeneration, reply.CreatedAt); err != nil {
		s.log.Error("conversation.orphan.release_abandon_failed", "module", "conversation", "operation_id", cmd.OperationID, "receipt_id", reply.ReceiptID, "cause", err.Error())
		return seam.OrphanReleaseReply{}, err
	}
	s.log.Info("conversation.orphan.released", "module", "conversation", "command_id", cmd.CommandID, "operation_id", cmd.OperationID, "action_operation_id", reply.ActionOperationID, "receipt_id", reply.ReceiptID, "conversation_id", cmd.ConversationID, "head_id", cmd.ExpectedHeadID, "generation", cmd.ExpectedGeneration, "prior_observation_id", cmd.ObservationID, "fresh_observation_id", observation.ObservationID, "remote_outcome", "unknown", "head_advanced", false)
	return reply, nil
}

// matchingDeadObservation requires the dead-owner inspection this release names
// to be one this process made for the same exact attachment and saved head.
func matchingDeadObservation(cmd seam.OrphanReleaseCommand, c orphanCandidate) error {
	rec, ok := orphanObservation(cmd.ObservationID)
	if !ok || rec.OperationID != cmd.OperationID || rec.ConversationID != cmd.ConversationID || rec.HeadID != cmd.ExpectedHeadID || rec.Generation != cmd.ExpectedGeneration {
		return orphanHeld("observation_missing", "Check the exact retained owner before releasing this hold.")
	}
	expected, err := orphanRequestJSON(cmd.OrphanInspectRequest)
	if err != nil {
		return err
	}
	if rec.Purpose != "inspection" || rec.RequestJSON != string(expected) || rec.Owner != c.owner || !c.identityKnown || rec.Identity != c.identity || rec.Observation.State != "dead" || rec.Observation.ObservedAt.IsZero() {
		return orphanHeld("observation_not_matching_dead_owner", "A matching dead-owner inspection is required for this exact attachment and saved conversation.")
	}
	return nil
}
