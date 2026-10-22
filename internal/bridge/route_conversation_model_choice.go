package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaConversationModelChoice = "gormlin.conversation.model_choice.v1"

func init() {
	for _, kind := range []Kind{KindQuery, KindCommand, KindReply} {
		schemaTable[kind][SchemaConversationModelChoice] = struct{}{}
	}
}

// One host-owned selection surface also serves onboarding's principal default.
// The endpoint comes from composition; the page cannot select another user.
func (r *Router) routeConversationModelChoice(env Envelope, deps Deps, log *slog.Logger) {
	store, hasChoices := deps.Conversations.(seam.ConversationModelChoiceStore)
	defaults, hasDefaults := deps.Conversations.(seam.ConversationModelDefaultStore)
	if !hasChoices || !hasDefaults || deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "The model-choice store is unavailable.", log)
		return
	}
	var request struct {
		Action                     string                `json:"action"`
		CommandID                  seam.OpaqueID         `json:"command_id"`
		AttachmentID               seam.OpaqueID         `json:"attachment_id"`
		ExpectedAttachmentRevision int64                 `json:"expected_attachment_revision"`
		ConversationID             seam.OpaqueID         `json:"conversation_id"`
		RouteModel                 seam.RouteModelIntent `json:"route_model"`
		Effort                     string                `json:"effort"`
	}
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Model choice requires a read or set action.", log)
		return
	}
	read := request.Action == "read" || request.Action == "read_default"
	write := request.Action == "set" || request.Action == "set_default" || request.Action == "set_effort"
	if env.Kind == KindQuery && !read || env.Kind == KindCommand && !write {
		r.replyError(env, seam.CodeProtocolUnqualified, "The model-choice action does not match its request kind.", log)
		return
	}
	owner := seam.CatalogActionOwner{CommandID: request.CommandID, Endpoint: *deps.Endpoint}
	lane := seam.LaneDiagnostic
	if write {
		lane = seam.LaneCommand
	}
	accepted, rejection := deps.Lanes.Submit(lane, env.CorrelationID, func(ctx context.Context) {
		var value any
		var err error
		switch request.Action {
		case "read_default":
			value, err = defaults.ReadConversationModelDefault(ctx, *deps.Endpoint)
		case "set_default":
			value, err = defaults.SetConversationModelDefault(ctx, seam.SetConversationModelDefaultCommand{CatalogActionOwner: owner, RouteModel: request.RouteModel})
		case "set":
			choice, setErr := store.SetConversationModelChoice(ctx, seam.SetConversationModelChoiceCommand{CatalogActionOwner: owner,
				AttachmentID: request.AttachmentID, ExpectedAttachmentRevision: request.ExpectedAttachmentRevision,
				ConversationID: request.ConversationID, RouteModel: request.RouteModel})
			value, err = choice, setErr
			if err == nil {
				err = resolveChoiceEffort(ctx, deps, &choice)
				value = choice
			}
		case "set_effort":
			_, setErr := store.SetConversationModelEffort(ctx, seam.SetConversationModelEffortCommand{CatalogActionOwner: owner,
				AttachmentID: request.AttachmentID, ExpectedAttachmentRevision: request.ExpectedAttachmentRevision,
				ConversationID: request.ConversationID, Effort: request.Effort})
			err = setErr
			if err == nil {
				value, err = readEffectiveConversationChoice(ctx, deps, store, request.ConversationID, log)
			}
		case "read":
			_, err = deps.Conversations.ValidateAttachment(ctx, seam.AttachmentCoordinate{Endpoint: *deps.Endpoint,
				AttachmentID: request.AttachmentID, AttachmentRevision: request.ExpectedAttachmentRevision, ConversationID: request.ConversationID})
			if err == nil {
				value, err = readEffectiveConversationChoice(ctx, deps, store, request.ConversationID, log)
			}
		}
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The model choice could not be read or saved.", log)
			return
		}
		field := "model_choice"
		if request.Action == "read_default" || request.Action == "set_default" {
			field = "model_default"
		}
		kind, payload := Outbound(KindReply, SchemaConversationModelChoice, env.CorrelationID,
			map[string]any{"schema_version": SchemaConversationModelChoice, "command_id": request.CommandID, field: value})
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}
