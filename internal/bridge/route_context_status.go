package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaContextStatus = seam.SchemaContextStatus

func init() {
	schemaTable[KindQuery][SchemaContextStatus] = struct{}{}
	schemaTable[KindReply][SchemaContextStatus] = struct{}{}
}

func projectContextRollover(value seam.ContextRollover) *seam.ContextRolloverStatus {
	if value.CommandID == "" {
		return nil
	}
	return &seam.ContextRolloverStatus{CommandID: value.CommandID, Phase: value.Phase,
		Cause: value.Cause, Predecessor: value.Predecessor, Successor: value.Successor,
		SessionMemoryRef: value.SessionMemoryRef, HandoffMemoryRef: value.HandoffMemoryRef}
}

func (r *Router) routeContextStatus(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Endpoint == nil || deps.Lanes == nil || deps.Conversations == nil ||
		deps.ContextCheckpointStatus == nil || deps.ContextRollovers == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Context status is unavailable.", log)
		return
	}
	var wire seam.ContextStatusRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 4096 || decoder.Decode(&wire) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		wire.AttachmentID == "" || wire.AttachmentRevision < 0 || wire.ConversationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "Context status requires an exact attachment and conversation coordinate.", log)
		return
	}
	request := wire.AttachmentCoordinate
	request.Endpoint = *deps.Endpoint
	ok, rejection := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		request := request
		if _, err := deps.Conversations.ValidateAttachment(ctx, request); err != nil {
			// A status read has nothing to be stale against: answer for the
			// attachment this window holds for the conversation now.
			current, resolveErr := currentStatusAttachment(ctx, deps, request.ConversationID)
			if resolveErr != nil {
				log.Info("context status attachment unresolved", "module", string(seam.ModuleBridge), "operation_id", env.CorrelationID,
					"conversation_id", request.ConversationID, "attachment_id", request.AttachmentID, "cause", "conversation_not_open_here")
				r.replyTypedError(env, resolveErr, seam.CodeAttachmentStale, "This conversation is not open in this window.", log)
				return
			}
			log.Info("context status attachment changed", "module", string(seam.ModuleBridge), "operation_id", env.CorrelationID,
				"conversation_id", request.ConversationID, "requested_attachment_id", request.AttachmentID,
				"attachment_id", current.AttachmentID, "decision", "answer_with_current_attachment")
			request = current
		}
		checkpoint, err := deps.ContextCheckpointStatus.ReadContextCheckpointStatus(ctx, request)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The context checkpoint status could not be read.", log)
			return
		}
		rollover, err := deps.ContextRollovers.ReadContextSuccessor(ctx, request.ConversationID)
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The context handoff status could not be read.", log)
			return
		}
		var predecessorRollover *seam.ContextRolloverStatus
		if reader, ok := deps.ContextRollovers.(seam.ContextPredecessorReader); ok {
			predecessor, readErr := reader.ReadContextPredecessor(ctx, request.ConversationID)
			if readErr != nil {
				r.replyTypedError(env, readErr, seam.CodeRouteUnavailable, "The context handoff origin could not be read.", log)
				return
			}
			if predecessor.Phase == "committed" && predecessor.Successor != nil && predecessor.Successor.ConversationID == request.ConversationID {
				predecessorRollover = projectContextRollover(predecessor)
			}
		}
		var nativeCheckpoint *seam.NativeContextCheckpointStatus
		if deps.NativeContextStatus != nil {
			nativeCheckpoint, err = deps.NativeContextStatus.ReadNativeContextCheckpointStatus(ctx, request)
			if err != nil {
				r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The native compaction confirmation could not be read.", log)
				return
			}
		}
		result := seam.ContextStatusReply{Checkpoint: checkpoint, NativeCheckpoint: nativeCheckpoint, Rollover: projectContextRollover(rollover), PredecessorRollover: predecessorRollover}
		kind, payload := OutboundWire(KindReply, SchemaContextStatus, env.CorrelationID, result)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// currentStatusAttachment resolves the attachment this endpoint currently holds
// for the conversation, using the same owner a send resolves through.
func currentStatusAttachment(ctx context.Context, deps Deps, conversationID seam.OpaqueID) (seam.AttachmentCoordinate, error) {
	owner, ok := deps.Conversations.(sendAttachmentOwner)
	if !ok {
		return seam.AttachmentCoordinate{}, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Context status is unavailable."}
	}
	return owner.CurrentSendAttachment(ctx, *deps.Endpoint, conversationID)
}
