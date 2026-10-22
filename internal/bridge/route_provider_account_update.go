package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaProviderAccountUpdate = seam.ProviderAccountUpdateSchema

func init() {
	schemaTable[KindCommand][SchemaProviderAccountUpdate] = struct{}{}
	schemaTable[KindReply][SchemaProviderAccountUpdate] = struct{}{}
}

// routeProviderAccountUpdate admits one account Save. A replace_key payload
// carries the new key: it is decoded once, handed to the owner, and cleared;
// nothing here logs a payload.
func (r *Router) routeProviderAccountUpdate(env Envelope, deps Deps, log *slog.Logger) {
	if env.Kind != KindCommand {
		r.replyError(env, seam.CodeBridgeUnknownSchema, "Provider account changes require a command.", log)
		return
	}
	if deps.AccountAdmin == nil || deps.Lanes == nil || deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) {
		r.replyError(env, seam.CodeRouteUnavailable, "Provider account changes are unavailable for this host endpoint.", log)
		return
	}
	request, err := decodeProviderAccountUpdate(env.Payload)
	if err != nil {
		r.replyError(env, seam.CodeProtocolUnqualified, "This account change was not well formed. Nothing was changed.", log)
		return
	}
	endpoint := *deps.Endpoint
	job := func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 120*time.Second)
		defer cancel()
		reply, callErr := deps.AccountAdmin.UpdateProviderAccount(ctx, request, endpoint)
		request.Secret = ""
		if callErr != nil {
			code := typedCode(callErr, seam.CodeRouteUnavailable)
			message := "The account change was not applied."
			var typed seam.TypedError
			if errors.As(callErr, &typed) && typed.Message != "" {
				message = typed.Message
			}
			log.Warn("provider account update refused", "code", code, "cause_type", modelAddCause(callErr), "action", request.Action)
			r.replyTypedError(env, callErr, code, message, log)
			return
		}
		if reply.CommandID != request.CommandID || reply.AccountID != request.AccountID || reply.ReceiptID == "" || reply.ResultingRevision == 0 {
			r.replyError(env, seam.CodeRouteUnavailable, "The account change returned no confirmed receipt. Refresh to see the current state.", log)
			return
		}
		reply.SchemaVersion = SchemaProviderAccountUpdate
		kind, payload := Outbound(KindReply, SchemaProviderAccountUpdate, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	}
	if ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, job); !ok {
		request.Secret = ""
		r.replyRejection(env, rejection, log)
	}
}

func decodeProviderAccountUpdate(raw json.RawMessage) (seam.ProviderAccountUpdate, error) {
	var request seam.ProviderAccountUpdate
	if len(raw) == 0 || len(raw) > 128*1024 {
		return request, errors.New("payload_size")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return seam.ProviderAccountUpdate{}, errors.New("payload_shape")
	}
	if err := requireEOF(decoder); err != nil {
		return seam.ProviderAccountUpdate{}, err
	}
	if !boundedModelText(string(request.CommandID)) || !boundedModelText(request.AccountID) || !request.Action.Valid() {
		return seam.ProviderAccountUpdate{}, errors.New("coordinate_invalid")
	}
	return request, nil
}
