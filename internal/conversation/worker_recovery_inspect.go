package conversation

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const nativeRecoveryAttachmentAction = "native-recovery-attachment"

func (s *Store) InspectNativeWorkerRecovery(ctx context.Context, inv seam.WorkerRecoveryInvocation) (seam.WorkerRecoveryReply, error) {
	var reply seam.WorkerRecoveryReply
	r, err := seam.DecodeWorkerRecoveryRequest(inv.Call.Arguments)
	if err != nil || r.Action != "inspect_native" || r.OperationID == "" {
		return reply, recoveryAuthError("worker_recovery_inspect_request", "The native inspection request is incomplete or invalid.")
	}
	canonical, err := seam.CanonicalWorkerRecoveryArguments(inv.Call.Arguments)
	if err != nil {
		return reply, recoveryAuthError("worker_recovery_inspect_request", err.Error())
	}
	inv.Call.Arguments = canonical
	actorEndpoint, err := s.ValidateWorkerRecoveryInvocation(ctx, inv, false)
	if err != nil {
		return reply, err
	}
	sourceAccepted, _, err := validateRecoverySourcePrincipal(ctx, nil, inv.Actor, r.OperationID)
	if err != nil {
		return reply, err
	}
	sourceHead, sourceGeneration := sourceAccepted.ConversationHeadID, sourceAccepted.ExpectedConversationGeneration
	if prior, found, e := readNativeAbandonForSource(ctx, nil, r.OperationID, sourceHead, sourceGeneration); e != nil {
		return reply, e
	} else if found {
		return seam.WorkerRecoveryReply{Action: r.Action, Abandonment: &prior}, nil
	}

	request := struct {
		Invocation seam.WorkerRecoveryInvocation
		Request    seam.WorkerRecoveryRequest
	}{inv, r}
	mutation, err := s.catalogAction(ctx, nativeRecoveryAttachmentAction,
		seam.CatalogActionOwner{CommandID: workerRecoveryAttachmentCommandID(inv), Endpoint: actorEndpoint}, request,
		func(ctx context.Context, _ *ledger.WriteTx, out *seam.ConversationMutation) error {
			if _, err := s.ValidateWorkerRecoveryInvocationTx(ctx, nil, inv, true); err != nil {
				return err
			}
			accepted, origin, err := validateRecoverySourcePrincipal(ctx, nil, inv.Actor, r.OperationID)
			if err != nil {
				return err
			}
			if accepted.ConversationHeadID == "" || accepted.ExpectedConversationGeneration < 0 || origin.ConversationID != accepted.ConversationID {
				return recoveryAuthError("worker_recovery_target", "The native inspection target does not match its accepted source.")
			}
			coord, err := coordinateTx(ctx, nil, accepted.ConversationID)
			if err != nil {
				return err
			}
			if coord.HeadID != accepted.ConversationHeadID || coord.Generation != accepted.ExpectedConversationGeneration {
				return recoveryAuthError("worker_recovery_head", "The native inspection target head changed.")
			}
			a, err := openAttachmentTx(ctx, nil, actorEndpoint, coord.ConversationID)
			if err != nil {
				return err
			}
			req := seam.OrphanInspectRequest{Recovery: &inv,
				AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: actorEndpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.Revision, ConversationID: coord.ConversationID},
				OperationID:          r.OperationID, ExpectedHeadID: accepted.ConversationHeadID, ExpectedGeneration: accepted.ExpectedConversationGeneration}
			candidate, err := loadOrphanTx(ctx, nil, req)
			if err != nil {
				return err
			}
			if !candidate.native || !candidate.nativeValid {
				return orphanHeld("native_candidate_invalid", "The source is not a qualified native recovery candidate.")
			}
			out.Conversation, out.Attachment = coord, &a
			return nil
		})
	if err != nil {
		return reply, err
	}
	if mutation.Attachment == nil {
		return reply, recoveryAuthError("worker_recovery_attachment", "The recovery attachment was not retained.")
	}
	req := seam.OrphanInspectRequest{Recovery: &inv,
		AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: actorEndpoint, AttachmentID: mutation.Attachment.AttachmentID, AttachmentRevision: mutation.Attachment.Revision, ConversationID: mutation.Conversation.ConversationID},
		OperationID:          r.OperationID, ExpectedHeadID: mutation.Conversation.HeadID, ExpectedGeneration: mutation.Conversation.Generation}
	view, err := s.InspectOrphan(ctx, req)
	if err != nil {
		return reply, err
	}
	return seam.WorkerRecoveryReply{Action: r.Action, AttachmentReceipt: &mutation, Inspection: &view}, nil
}

func readNativeAbandonForSource(ctx context.Context, q catalogReader, source, head seam.OpaqueID, generation int) (seam.NativeOrphanReleaseReply, bool, error) {
	raw, receipt, found, err := joinNativeAbandonForSource(ctx, source)
	if err != nil || !found {
		return seam.NativeOrphanReleaseReply{}, false, err
	}
	if len(raw) > maxJournalPayload {
		return seam.NativeOrphanReleaseReply{}, false, recoveryAuthError("worker_recovery_abandonment_bounds", "The retained abandonment reply is too large.")
	}
	var saved seam.NativeOrphanReleaseReply
	if json.Unmarshal([]byte(raw), &saved) != nil || saved.Context.HeadID != head || saved.Context.Generation != generation {
		return seam.NativeOrphanReleaseReply{}, false, recoveryAuthError("worker_recovery_abandonment_mismatch", "The retained abandonment does not match the requested source head.")
	}
	validated, err := readNativeAbandonActionTx(ctx, q, source, seam.OpaqueID(receipt))
	return validated, true, err
}
