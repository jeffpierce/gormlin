package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaContextStatus = "gormlin.context.status.v1"

func init() {
	schemaTable[KindQuery][SchemaContextStatus] = struct{}{}
	schemaTable[KindReply][SchemaContextStatus] = struct{}{}
}

type contextStatusReply struct {
	Checkpoint          *seam.ContextCheckpointStatus       `json:"checkpoint,omitempty"`
	NativeCheckpoint    *seam.NativeContextCheckpointStatus `json:"native_checkpoint,omitempty"`
	Rollover            *contextRolloverStatus              `json:"rollover,omitempty"`
	PredecessorRollover *contextRolloverStatus              `json:"predecessor_rollover,omitempty"`
}

type contextRolloverStatus struct {
	CommandID        seam.OpaqueID                `json:"command_id"`
	Phase            string                       `json:"phase"`
	Cause            string                       `json:"cause,omitempty"`
	Predecessor      seam.ConversationCoordinate  `json:"predecessor"`
	Successor        *seam.ConversationCoordinate `json:"successor,omitempty"`
	SessionMemoryRef string                       `json:"session_memory_ref,omitempty"`
	HandoffMemoryRef string                       `json:"handoff_memory_ref,omitempty"`
}

func projectContextRollover(value seam.ContextRollover) *contextRolloverStatus {
	if value.CommandID == "" {
		return nil
	}
	return &contextRolloverStatus{CommandID: value.CommandID, Phase: value.Phase,
		Cause: value.Cause, Predecessor: value.Predecessor, Successor: value.Successor,
		SessionMemoryRef: value.SessionMemoryRef, HandoffMemoryRef: value.HandoffMemoryRef}
}

func (r *Router) routeContextStatus(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Endpoint == nil || deps.Lanes == nil || deps.Conversations == nil ||
		deps.ContextCheckpointStatus == nil || deps.ContextRollovers == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Context status is unavailable.", log)
		return
	}
	var request seam.AttachmentCoordinate
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 4096 || decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		request.AttachmentID == "" || request.AttachmentRevision < 0 || request.ConversationID == "" {
		r.replyError(env, seam.CodeProtocolUnqualified, "Context status requires an exact attachment and conversation coordinate.", log)
		return
	}
	request.Endpoint = *deps.Endpoint
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		if _, err := deps.Conversations.ValidateAttachment(ctx, request); err != nil {
			r.replyTypedError(env, err, seam.CodeAttachmentStale, "The selected conversation attachment is no longer current.", log)
			return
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
		var predecessorRollover *contextRolloverStatus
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
		result := contextStatusReply{Checkpoint: checkpoint, NativeCheckpoint: nativeCheckpoint, Rollover: projectContextRollover(rollover), PredecessorRollover: predecessorRollover}
		kind, payload := Outbound(KindReply, SchemaContextStatus, env.CorrelationID, result)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
