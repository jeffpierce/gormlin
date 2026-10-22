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

const SchemaProviderAccountSignIn = seam.ProviderAccountSignInSchema

func init() {
	schemaTable[KindCommand][SchemaProviderAccountSignIn] = struct{}{}
	schemaTable[KindReply][SchemaProviderAccountSignIn] = struct{}{}
}

func (r *Router) routeProviderAccountSignIn(env Envelope, deps Deps, log *slog.Logger) {
	if env.Kind != KindCommand {
		r.replyError(env, seam.CodeBridgeUnknownSchema, "Account sign-in requires a command.", log)
		return
	}
	if deps.AccountSignIn == nil || deps.Lanes == nil || deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) {
		r.replyError(env, seam.CodeRouteUnavailable, "Account sign-in is unavailable for this host endpoint.", log)
		return
	}
	var request seam.ProviderAccountSignIn
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if len(env.Payload) == 0 || len(env.Payload) > 4096 || decoder.Decode(&request) != nil || requireEOF(decoder) != nil ||
		!boundedModelText(string(request.CommandID)) || !boundedModelText(request.AccountID) {
		r.replyError(env, seam.CodeProtocolUnqualified, "This sign-in request was not well formed.", log)
		return
	}
	endpoint := *deps.Endpoint
	job := func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		reply, err := deps.AccountSignIn.LaunchAccountSignIn(ctx, request, endpoint)
		if err != nil {
			message := "Gormlin could not open the sign-in for this account."
			var typed seam.TypedError
			if errors.As(err, &typed) && typed.Message != "" {
				message = typed.Message
			}
			r.replyTypedError(env, err, typedCode(err, seam.CodeRouteUnavailable), message, log)
			return
		}
		reply.SchemaVersion = SchemaProviderAccountSignIn
		kind, payload := Outbound(KindReply, SchemaProviderAccountSignIn, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	}
	if ok, rejection := deps.Lanes.SubmitRecovery(seam.LaneCommand, env.CorrelationID, job); !ok {
		r.replyRejection(env, rejection, log)
	}
}
