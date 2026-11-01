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

const SchemaConversationSelection = "gormlin.conversation.selection.v1"
const SchemaAgentRoute = "gormlin.conversation.agent-route.v1"
const SchemaConversationWindowState = "gormlin.conversation.window-state.v1"

func init() {
	for _, schema := range []string{SchemaConversationSelection, SchemaAgentRoute, SchemaConversationWindowState} {
		for _, kind := range []Kind{KindQuery, KindCommand, KindReply} {
			schemaTable[kind][schema] = struct{}{}
		}
	}
}

func continuityDecode(env Envelope, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) > 64<<10 || decoder.Decode(target) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		return seam.TypedError{Code: seam.CodeProtocolUnqualified, Message: "The conversation continuity request is malformed."}
	}
	return nil
}

func (r *Router) routeAgentContinuity(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Conversations == nil || deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Conversation continuity is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejected := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		body, err := continuityRequest(ctx, env, deps)
		if err != nil {
			logRefusalContext(log, "conversation continuity refused", err, seam.CodeRouteUnavailable, "schema", env.SchemaVersion, "code", typedCode(err, seam.CodeRouteUnavailable))
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejected, log)
	}
}

func continuityRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	if env.SchemaVersion == SchemaConversationWindowState {
		store, ok := deps.Conversations.(seam.ConversationWindowStateStore)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Saved chat tabs are unavailable."}
		}
		if env.Kind == KindQuery {
			if err := continuityDecode(env, &struct{}{}); err != nil {
				return nil, err
			}
			state, err := store.ReadWindowConversationState(ctx, *deps.Endpoint)
			return map[string]any{"schema_version": env.SchemaVersion, "window_state": state}, err
		}
		var command seam.WindowConversationStateCommand
		if err := continuityDecode(env, &command); err != nil {
			return nil, err
		}
		receipt, err := store.SetWindowConversationState(ctx, *deps.Endpoint, command)
		return map[string]any{"schema_version": env.SchemaVersion, "command_id": receipt.CommandID,
			"receipt_id": receipt.ReceiptID, "window_state": receipt.State}, err
	}
	if env.SchemaVersion == SchemaConversationSelection {
		store, ok := deps.Conversations.(seam.ConversationSelectionStore)
		if !ok {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Saved conversation selection is unavailable."}
		}
		if env.Kind == KindQuery {
			if err := continuityDecode(env, &struct{}{}); err != nil {
				return nil, err
			}
			selection, err := store.ReadConversationSelection(ctx, *deps.Endpoint)
			return map[string]any{"schema_version": env.SchemaVersion, "selection": selection}, err
		}
		var command seam.ConversationSelectionCommand
		if err := continuityDecode(env, &command); err != nil {
			return nil, err
		}
		command.Endpoint = *deps.Endpoint
		receipt, err := store.SetConversationSelection(ctx, command)
		return map[string]any{"schema_version": env.SchemaVersion, "command_id": receipt.CommandID, "receipt_id": receipt.ReceiptID, "selection": receipt.Selection}, err
	}
	store, ok := deps.Conversations.(seam.AgentRouteStore)
	if !ok {
		return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Standing-agent destinations are unavailable."}
	}
	if env.Kind == KindQuery {
		var query struct {
			StandingAgentID seam.OpaqueID `json:"standing_agent_id"`
		}
		if err := continuityDecode(env, &query); err != nil {
			return nil, err
		}
		route, err := store.ReadAgentRoute(ctx, query.StandingAgentID)
		return map[string]any{"schema_version": env.SchemaVersion, "agent_route": route}, err
	}
	var command seam.SelectAgentRouteCommand
	if err := continuityDecode(env, &command); err != nil {
		return nil, err
	}
	command.Endpoint = *deps.Endpoint
	receipt, err := store.SelectAgentRoute(ctx, command)
	return map[string]any{"schema_version": env.SchemaVersion, "command_id": receipt.CommandID, "receipt_id": receipt.ReceiptID, "agent_route": receipt.AgentRoute}, err
}
