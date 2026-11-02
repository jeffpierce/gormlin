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

const SchemaConversationWorkspace = seam.SchemaConversationWorkspace

func init() {
	for _, kind := range []Kind{KindQuery, KindCommand, KindReply} {
		schemaTable[kind][SchemaConversationWorkspace] = struct{}{}
	}
}

func (r *Router) routeConversationWorkspace(env Envelope, deps Deps, log *slog.Logger) {
	store, ok := deps.Conversations.(seam.ConversationWorkspaceStore)
	if !ok || deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Conversation repository settings are unavailable.", log)
		return
	}
	var request seam.ConversationWorkspaceRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 64<<10 || decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF ||
		(env.Kind == KindQuery && request.Action != seam.WorkspaceActionRead) || (env.Kind == KindCommand && request.Action != seam.WorkspaceActionSet) {
		r.replyError(env, seam.CodeProtocolUnqualified, "Conversation repository settings require a qualified read or set action.", log)
		return
	}
	request.Endpoint = *deps.Endpoint
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		var result any
		var err error
		if request.Action == seam.WorkspaceActionRead {
			_, err = deps.Conversations.ValidateAttachment(ctx, seam.AttachmentCoordinate{
				Endpoint: request.Endpoint, AttachmentID: request.AttachmentID,
				ConversationID: request.ConversationID,
			})
			if err == nil {
				var value seam.ConversationWorkspace
				value, err = store.ReadConversationWorkspace(ctx, request.ConversationID)
				result = seam.ConversationWorkspaceReadReply{SchemaVersion: SchemaConversationWorkspace, Workspace: value}
			}
		} else {
			var receipt seam.ConversationMutation
			receipt, err = store.SetConversationWorkspace(ctx, request.SetConversationWorkspaceCommand)
			result = seam.ConversationWorkspaceSetReply{SchemaVersion: SchemaConversationWorkspace, CommandID: receipt.CommandID,
				ReceiptID: receipt.ReceiptID, Workspace: receipt.Workspace}
		}
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, SchemaConversationWorkspace, env.CorrelationID, result)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
