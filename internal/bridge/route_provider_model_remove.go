package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaProviderModelsRemove = seam.ProviderModelRemoveSchema

func init() {
	schemaTable[KindCommand][SchemaProviderModelsRemove] = struct{}{}
	schemaTable[KindReply][SchemaProviderModelsRemove] = struct{}{}
}

func (r *Router) routeProviderModelRemove(env Envelope, deps Deps, log *slog.Logger) {
	if env.Kind != KindCommand {
		r.replyError(env, seam.CodeBridgeUnknownSchema, "Provider model removal requires a command.", log)
		return
	}
	if deps.ModelAdmin == nil || deps.Lanes == nil || deps.Endpoint == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Provider model removal is unavailable for this host endpoint.", log)
		return
	}
	request, err := decodeProviderModelRemove(env.Payload)
	if err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Provider model removal request is not valid. Keep the exact command and request for correction.", log)
		return
	}
	endpoint := *deps.Endpoint
	job := func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		reply, callErr := deps.ModelAdmin.RemoveModelBinding(ctx, request, endpoint)
		if callErr != nil {
			code, message := modelRemoveError(callErr)
			log.Warn("provider model removal unavailable", "code", code, "cause_type", modelAddCause(callErr))
			r.replyTypedError(env, callErr, code, message, log)
			return
		}
		if reply.SchemaVersion == "" {
			reply.SchemaVersion = SchemaProviderModelsRemove
		}
		kind, payload := OutboundWire(KindReply, SchemaProviderModelsRemove, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	}
	if ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneCommand, env, job); !ok {
		r.replyRejection(env, rejection, log)
	}
}

func decodeProviderModelRemove(raw json.RawMessage) (seam.ProviderModelRemove, error) {
	var request seam.ProviderModelRemove
	if len(raw) == 0 || len(raw) > modelAddPayloadLimit {
		return request, errors.New("payload_size")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, err
	}
	if err := requireEOF(decoder); err != nil {
		return request, err
	}
	b := request.TargetBinding
	for _, value := range []string{string(request.CommandID), string(b.ModelBindingID), string(b.AccountID), string(b.RouteInstanceID), string(b.RouteTypeID), b.VendorModelID, request.CredentialReferenceID, request.BillingLaneID} {
		if !boundedModelText(value) {
			return request, errors.New("text_bounds")
		}
	}
	if b.RouteGeneration < 1 || !b.ExecutionMode.Valid() {
		return request, errors.New("coordinate_invalid")
	}
	return request, nil
}

func modelRemoveError(err error) (seam.Code, string) {
	code := typedCode(err, seam.CodeRouteUnavailable)
	switch code {
	case seam.CodeRouteUnavailable:
		if modelAddCause(err) == "model_topology_unavailable" {
			return code, "Provider settings are unavailable. Try again when they are ready."
		}
		return code, "Gormlin could not confirm model removal. Check provider settings before retrying."
	case seam.CodeConfigStale:
		return code, "Settings kept changing during model removal. Try again."
	case seam.CodeConfigConflict, seam.CodeCommitConflict:
		switch modelAddCause(err) {
		case "model_binding_is_conversation_default":
			return code, "This model is the conversation default. Change the default before removing it."
		case "model_binding_is_fallback_source":
			return code, "This model is a fallback source. Change the fallback policy before removing it."
		case "model_binding_is_fallback_target":
			return code, "This model is a fallback target. Change the fallback policy before removing it."
		case "model_binding_is_standing_agent_default":
			return code, "This model is a standing-agent default. Change that agent's default before removing it."
		case "model_last_enabled_binding":
			return code, "This is the route's last enabled model. Add another enabled model on the route before removing it."
		case "model_target_changed":
			return code, "This model changed or is no longer enabled on its route. Refresh provider settings before trying again."
		default:
			return code, "The provider model removal could not be confirmed after a configuration conflict. Keep the exact command and request for retry or readback."
		}
	case seam.CodeProtocolUnqualified:
		return code, "The provider model removal was refused by host validation. Keep the exact command and request; no new command was created."
	default:
		return code, "Provider model removal was not confirmed. Keep the exact command and request for retry or readback; no new command was created."
	}
}
