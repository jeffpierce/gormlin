package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
)

func init() {
	schemaTable[KindQuery][seam.ProviderProbeOutcomeSchema] = struct{}{}
	schemaTable[KindReply][seam.ProviderProbeOutcomeSchema] = struct{}{}
}

func (r *Router) routeProviderProbeOutcome(env Envelope, deps Deps, log *slog.Logger) {
	reader, available := deps.AccountAdmin.(seam.ProviderProbeOutcomeReader)
	if !available || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Probe outcome history is unavailable.", log)
		return
	}
	var request seam.ProviderProbeOutcomeRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if env.Kind != KindQuery || decoder.Decode(&request) != nil || requireEOF(decoder) != nil ||
		!boundedModelText(string(request.CommandID)) || !boundedModelText(request.AccountID) {
		r.replyError(env, seam.CodeProtocolUnqualified, "A probe outcome read requires its command and account.", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		reply, err := reader.ReadProviderProbeOutcome(ctx, request)
		if err != nil {
			r.replyError(env, seam.CodeRouteUnavailable, "The probe outcome could not be read.", log)
			return
		}
		kind, payload := OutboundWire(KindReply, seam.ProviderProbeOutcomeSchema, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
