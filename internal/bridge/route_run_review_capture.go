package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindCommand][seam.SchemaRunReviewCapture] = struct{}{}
	schemaTable[KindReply][seam.SchemaRunReviewCapture] = struct{}{}
}

func (r *Router) routeRunReviewCapture(env Envelope, deps Deps, log *slog.Logger) {
	capture, ok := deps.Review.(seam.RunReviewCapture)
	if !ok || deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Run review capture authority is unavailable.", log)
		return
	}
	var command seam.RunReviewCaptureCommand
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&command) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed run review capture command.", log)
		return
	}
	endpoint := *deps.Endpoint
	ok, rejection := deps.Lanes.Submit(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 90*time.Second)
		defer cancel()
		started := time.Now()
		reply, err := capture.CaptureRunReview(ctx, endpoint, command)
		if err != nil {
			log.Warn("run review capture failed", runCaptureFailureAttrs(command, err)...)
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		log.Info("run review capture replied", "run_id", command.SourceSet.RunID, "source_set_id", command.SourceSet.SourceSetID, "command_id", command.CommandID, "replayed", reply.Replayed, "duration_ms", time.Since(started).Milliseconds())
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func runCaptureFailureAttrs(command seam.RunReviewCaptureCommand, err error) []any {
	attrs := []any{"run_id", command.SourceSet.RunID, "source_set_id", command.SourceSet.SourceSetID,
		"command_id", command.CommandID, "error_type", fmt.Sprintf("%T", err)}
	var value seam.TypedError
	var pointer *seam.TypedError
	if !errors.As(err, &value) {
		if !errors.As(err, &pointer) || pointer == nil {
			return attrs
		}
		value = *pointer
	}
	return append(attrs, "code", value.Code, "cause_source", value.UnderlyingCause.Source, "cause_type", value.UnderlyingCause.Type)
}
