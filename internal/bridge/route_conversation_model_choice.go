package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaConversationModelChoice = seam.SchemaConversationModelChoice

var errWindowChoiceUnavailable = errors.New("conversation window choice store is unavailable")
var errChoiceAttachmentUnavailable = errors.New("conversation model choice attachment validation is unavailable")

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
	var request seam.ConversationModelChoiceRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&request) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Model choice requires a read or set action.", log)
		return
	}
	read := request.Action == seam.ModelChoiceRead || request.Action == seam.ModelChoiceReadDef
	write := request.Action == seam.ModelChoiceSet || request.Action == seam.ModelChoiceSetDefault || request.Action == seam.ModelChoiceSetEffort || request.Action == seam.ModelChoiceSetWindow
	var route seam.RouteModelIntent
	if request.RouteModel != nil {
		route = *request.RouteModel
	}
	if env.Kind == KindQuery && !read || env.Kind == KindCommand && !write {
		r.replyError(env, seam.CodeProtocolUnqualified, "The model-choice action does not match its request kind.", log)
		return
	}
	owner := seam.CatalogActionOwner{CommandID: request.CommandID, Endpoint: *deps.Endpoint}
	lane := seam.LaneDiagnostic
	if write {
		lane = seam.LaneCommand
	}
	accepted, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		reply := seam.ConversationModelChoiceReply{SchemaVersion: SchemaConversationModelChoice, CommandID: request.CommandID}
		var err error
		switch request.Action {
		case seam.ModelChoiceReadDef:
			var value seam.ConversationModelDefault
			value, err = defaults.ReadConversationModelDefault(ctx, *deps.Endpoint)
			reply.ModelDefault = &value
		case seam.ModelChoiceSetDefault:
			var value seam.ConversationModelDefault
			value, err = defaults.SetConversationModelDefault(ctx, seam.SetConversationModelDefaultCommand{CatalogActionOwner: owner, RouteModel: route})
			reply.ModelDefault = &value
		case seam.ModelChoiceSet:
			choice, setErr := store.SetConversationModelChoice(ctx, seam.SetConversationModelChoiceCommand{CatalogActionOwner: owner,
				AttachmentID: request.AttachmentID, AttachmentRevision: request.AttachmentRevision,
				ConversationID: request.ConversationID, RouteModel: route})
			err = setErr
			if err == nil {
				err = resolveChoiceEffort(ctx, deps, &choice)
			}
			reply.ModelChoice = &choice
		case seam.ModelChoiceSetEffort:
			_, setErr := store.SetConversationModelEffort(ctx, seam.SetConversationModelEffortCommand{CatalogActionOwner: owner,
				AttachmentID: request.AttachmentID, AttachmentRevision: request.AttachmentRevision,
				ConversationID: request.ConversationID, Effort: request.Effort})
			err = setErr
			if err == nil {
				var value seam.ConversationModelChoice
				value, err = readEffectiveConversationChoice(ctx, deps, store, request.ConversationID, log)
				reply.ModelChoice = &value
			}
		case seam.ModelChoiceSetWindow:
			windows, hasWindows := deps.Conversations.(seam.ConversationWindowChoiceStore)
			if !hasWindows {
				err = errWindowChoiceUnavailable
				break
			}
			_, setErr := windows.SetConversationWindowChoice(ctx, seam.SetConversationWindowChoiceCommand{CatalogActionOwner: owner,
				AttachmentID: request.AttachmentID, AttachmentRevision: request.AttachmentRevision,
				ConversationID: request.ConversationID, WindowChoice: request.WindowChoice})
			err = setErr
			if err == nil {
				var value seam.ConversationModelChoice
				value, err = readEffectiveConversationChoice(ctx, deps, store, request.ConversationID, log)
				reply.ModelChoice = &value
			}
		case seam.ModelChoiceRead:
			validator, ok := deps.Conversations.(seam.ConversationModelChoiceAttachmentValidator)
			if !ok {
				err = errChoiceAttachmentUnavailable
				break
			}
			err = validator.ValidateModelChoiceAttachment(ctx, seam.AttachmentCoordinate{Endpoint: *deps.Endpoint,
				AttachmentID: request.AttachmentID, AttachmentRevision: request.AttachmentRevision, ConversationID: request.ConversationID})
			if err == nil {
				var value seam.ConversationModelChoice
				value, err = readEffectiveConversationChoice(ctx, deps, store, request.ConversationID, log)
				if err == nil {
					err = validator.ValidateModelChoiceAttachment(ctx, seam.AttachmentCoordinate{Endpoint: *deps.Endpoint,
						AttachmentID: request.AttachmentID, AttachmentRevision: request.AttachmentRevision, ConversationID: request.ConversationID})
				}
				if err == nil {
					reply.ModelChoice = &value
				}
			}
		}
		if err != nil {
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The model choice could not be read or saved.", log)
			return
		}
		kind, payload := OutboundWire(KindReply, SchemaConversationModelChoice, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !accepted {
		r.replyRejection(env, rejection, log)
	}
}
