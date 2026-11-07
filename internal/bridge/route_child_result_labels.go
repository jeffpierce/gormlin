package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaChildResultLabels = seam.ChildResultLabelsSchema

func init() {
	schemaTable[KindQuery][SchemaChildResultLabels] = struct{}{}
	schemaTable[KindReply][SchemaChildResultLabels] = struct{}{}
}

// routeChildResultLabels labels up to ChildResultLabelsMax results in one lane
// slot. Each id is authorized and read exactly like the single label read; an
// id that cannot be labelled is reported beside the others, never failing them.
func (r *Router) routeChildResultLabels(env Envelope, deps Deps, log *slog.Logger) {
	if deps.Endpoint == nil || deps.Lanes == nil || deps.ChildResultLabels == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "The child result label reader is unavailable.", log)
		return
	}
	if len(env.Payload) > 32<<10 {
		r.replyError(env, seam.CodeProtocolUnqualified, "The child result label request exceeds its identity bound.", log)
		return
	}
	var req seam.ChildResultLabelsRequest
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&req) != nil || decoder.Decode(&struct{}{}) != io.EOF || len(req.ResultIDs) == 0 || len(req.ResultIDs) > seam.ChildResultLabelsMax {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed child result label request.", log)
		return
	}
	for _, id := range req.ResultIDs {
		if id == "" {
			r.replyError(env, seam.CodeProtocolUnqualified, "Malformed child result label request.", log)
			return
		}
	}
	endpoint := *deps.Endpoint
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		start := time.Now()
		reply := seam.ChildResultLabelsReply{SchemaVersion: SchemaChildResultLabels,
			Labels: make([]seam.ChildResultLabel, 0, len(req.ResultIDs)), Unavailable: []seam.ChildResultLabelUnavailable{}}
		for _, id := range req.ResultIDs {
			label, err := deps.ChildResultLabels.ReadChildResultLabel(ctx, seam.ChildResultObservationRequest{Endpoint: endpoint, ResultID: id})
			if err == nil {
				reply.Labels = append(reply.Labels, label)
				continue
			}
			message, code := "The host could not authorize this child result read.", string(seam.CodeRouteUnavailable)
			var typed seam.TypedError
			if errors.As(err, &typed) {
				code = string(typed.Code)
				if typed.Message != "" {
					message = typed.Message
				}
			}
			log.Info("child result label unavailable", "module", "bridge", "correlation_id", env.CorrelationID, "result_id", id, "code", code, "cause", message)
			reply.Unavailable = append(reply.Unavailable, seam.ChildResultLabelUnavailable{ResultID: id, Code: code, Message: message})
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		log.Info("child result labels read", "module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID,
			"requested", len(req.ResultIDs), "labelled", len(reply.Labels), "unavailable", len(reply.Unavailable), "elapsed_ms", time.Since(start).Milliseconds())
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
