package conversation

import (
	"context"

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
	sourceAccepted, _, err := readAcceptedDispatch(ctx, r.OperationID)
	if err != nil {
		return reply, err
	}
	sourceHead, sourceGeneration := sourceAccepted.ConversationHeadID, sourceAccepted.ExpectedConversationGeneration
	if prior, found, e := readNativeAbandonForSource(r.OperationID, sourceHead, sourceGeneration); e != nil {
		return reply, e
	} else if found {
		return seam.WorkerRecoveryReply{Action: r.Action, Abandonment: &prior}, nil
	}

	req, mutation, err := s.nativeWorkerRecoveryTarget(ctx, inv, r, actorEndpoint)
	if err != nil {
		return reply, err
	}
	view, err := s.InspectOrphan(ctx, req)
	if err != nil {
		return reply, err
	}
	return seam.WorkerRecoveryReply{Action: r.Action, AttachmentReceipt: &mutation, Inspection: &view}, nil
}

func (s *Store) nativeWorkerRecoveryTarget(ctx context.Context, inv seam.WorkerRecoveryInvocation, r seam.WorkerRecoveryRequest, actorEndpoint seam.SurfaceEndpoint) (seam.OrphanInspectRequest, seam.ConversationMutation, error) {
	request := struct {
		Invocation seam.WorkerRecoveryInvocation
		Request    seam.WorkerRecoveryRequest
	}{inv, r}
	mutation, err := s.catalogAction(ctx, nativeRecoveryAttachmentAction,
		seam.CatalogActionOwner{CommandID: workerRecoveryAttachmentCommandID(inv), Endpoint: actorEndpoint}, request,
		func(ctx context.Context, out *seam.ConversationMutation) error {
			if _, err := s.ValidateWorkerRecoveryInvocation(ctx, inv, true); err != nil {
				return err
			}
			accepted, origin, err := readAcceptedDispatch(ctx, r.OperationID)
			if err != nil {
				return err
			}
			if accepted.ConversationHeadID == "" || accepted.ExpectedConversationGeneration < 0 || origin.ConversationID != accepted.ConversationID {
				return recoveryAuthError("worker_recovery_target", "The native inspection target does not match its accepted source.")
			}
			coord, err := readCoordinate(ctx, accepted.ConversationID)
			if err != nil {
				return err
			}
			a, err := openAttachment(ctx, actorEndpoint, coord.ConversationID)
			if err != nil {
				return err
			}
			req := seam.OrphanInspectRequest{Recovery: &inv,
				AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: actorEndpoint, AttachmentID: a.AttachmentID, AttachmentRevision: a.Revision, ConversationID: coord.ConversationID},
				OperationID:          r.OperationID}
			candidate, err := loadOrphanTarget(ctx, &req)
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
		return seam.OrphanInspectRequest{}, mutation, err
	}
	if mutation.Attachment == nil {
		return seam.OrphanInspectRequest{}, mutation, recoveryAuthError("worker_recovery_attachment", "The recovery attachment was not retained.")
	}
	req := seam.OrphanInspectRequest{Recovery: &inv,
		AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: actorEndpoint, AttachmentID: mutation.Attachment.AttachmentID, AttachmentRevision: mutation.Attachment.Revision, ConversationID: mutation.Conversation.ConversationID},
		OperationID:          r.OperationID}
	return req, mutation, nil
}

func readNativeAbandonForSource(source, head seam.OpaqueID, generation int) (seam.NativeOrphanReleaseReply, bool, error) {
	saved, found := completedNativeAbandonment(source)
	if found && (saved.Context.HeadID != head || saved.Context.Generation != generation) {
		return seam.NativeOrphanReleaseReply{}, false, recoveryAuthError("worker_recovery_abandonment_mismatch", "The retained abandonment does not match the requested source head.")
	}
	return saved, found, nil
}
