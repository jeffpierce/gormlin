package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaProviderModelsAdd = seam.ProviderModelAddSchema

const modelAddPayloadLimit = 8 << 10

func init() {
	schemaTable[KindCommand][SchemaProviderModelsAdd] = struct{}{}
	schemaTable[KindReply][SchemaProviderModelsAdd] = struct{}{}
}

func (r *Router) routeProviderModelAdd(env Envelope, deps Deps, log *slog.Logger) {
	if env.Kind != KindCommand {
		r.replyError(env, seam.CodeBridgeUnknownSchema, "Provider model addition requires a command.", log)
		return
	}
	if deps.ModelAdmin == nil || deps.Lanes == nil || deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) {
		r.replyError(env, seam.CodeRouteUnavailable, "Provider model addition is unavailable for this host endpoint.", log)
		return
	}
	request, err := decodeProviderModelAdd(env.Payload)
	if err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "Provider model addition request is not valid. Keep the exact command and request for correction.", log)
		return
	}
	endpoint := *deps.Endpoint
	job := func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		reply, callErr := deps.ModelAdmin.AddModelBinding(ctx, request, endpoint)
		if callErr != nil {
			code, message := modelAddError(callErr)
			log.Warn("provider model addition unavailable", "code", code, "cause_type", modelAddCause(callErr))
			r.replyTypedError(env, callErr, code, message, log)
			return
		}
		if reply.SchemaVersion != "" && reply.SchemaVersion != SchemaProviderModelsAdd {
			r.replyError(env, seam.CodeRouteUnavailable, "Provider model addition returned an unrecognized receipt schema. Keep the exact command and request for retry/readback.", log)
			return
		}
		if reply.SchemaVersion == "" {
			reply.SchemaVersion = SchemaProviderModelsAdd
		}
		if reply.CommandID != request.CommandID || reply.ModelBindingID != request.ModelBindingID || reply.ReceiptID == "" || reply.ResultingRevision == 0 {
			r.replyError(env, seam.CodeRouteUnavailable, "Provider model addition returned no confirmed receipt. Keep the exact command and request for retry/readback.", log)
			return
		}
		kind, payload := Outbound(KindReply, SchemaProviderModelsAdd, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	}
	if ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, job); !ok {
		r.replyRejection(env, rejection, log)
	}
}

func decodeProviderModelAdd(raw json.RawMessage) (seam.ProviderModelAdd, error) {
	var request seam.ProviderModelAdd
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
	base := request.BaseBinding
	for _, value := range []string{string(request.CommandID), string(base.ModelBindingID), string(base.AccountID), string(base.RouteInstanceID), string(base.RouteTypeID), base.VendorModelID, request.CredentialReferenceID, request.BillingLaneID, request.ModelBindingID, request.VendorModelID, request.Label} {
		if !boundedModelText(value) {
			return request, errors.New("text_bounds")
		}
	}
	if request.ExpectedRevision == 0 || base.RouteGeneration < 1 || !base.ExecutionMode.Valid() || request.SelectionSource != "manual" && request.SelectionSource != "discovered" {
		return request, errors.New("coordinate_invalid")
	}
	if request.SelectionSource == "discovered" {
		if !boundedModelText(request.ObservationID) {
			return request, errors.New("observation_required")
		}
	} else if request.ObservationID != "" {
		return request, errors.New("manual_observation_forbidden")
	}
	return request, nil
}

func requireEOF(decoder *json.Decoder) error {
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return errors.New("trailing_json")
	}
	return nil
}

func boundedModelText(value string) bool {
	return strings.TrimSpace(value) != "" && len(value) <= 256 && utf8.ValidString(value) && strings.IndexFunc(value, unicode.IsControl) < 0
}

func validEndpoint(endpoint seam.SurfaceEndpoint) bool {
	return endpoint.EndpointID != "" && endpoint.PrincipalID != "" && endpoint.Generation > 0
}

func modelAddError(err error) (seam.Code, string) {
	code := typedCode(err, seam.CodeRouteUnavailable)
	if message, ok := retiredBindingMessage(err); ok {
		return code, message
	}
	switch code {
	case seam.CodeConfigStale:
		return code, "Configuration changed before provider model addition. Keep the exact command and request, refresh, then retry or read back."
	case seam.CodeConfigConflict, seam.CodeCommitConflict:
		return code, "The provider model addition could not be confirmed after a configuration conflict. Keep the exact command and request for retry or readback."
	case seam.CodeProtocolUnqualified:
		return code, "The provider model addition was refused by host validation. Keep the exact command and request; no new command was created."
	default:
		return code, "Provider model addition was not confirmed. Keep the exact command and request for retry or readback; no new command was created."
	}
}

func modelAddCause(err error) string {
	var typed seam.TypedError
	if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
		return typed.UnderlyingCause.Type
	}
	return "controller_unavailable"
}
