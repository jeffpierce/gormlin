package bridge

import (
	"encoding/json"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Encode the normalized inner reply once so the byte count describes the
// payload actually handed to the bridge, excluding the transport envelope.
func (r *Router) replyJobsRead(env Envelope, log *slog.Logger, arrived, started time.Time, schema string, body any, rows, limit int) {
	raw, err := json.Marshal(NormalizeWire(body))
	if err != nil {
		logJobsRead(log, env, arrived, started, rows, 0, "encode_failed", err)
		if schema == seam.DAGSnapshotSchema || schema == seam.DAGRunSummariesPageSchema {
			r.replyError(env, seam.CodeDAGInvalid, "The DAG reply could not be encoded.", log)
		} else {
			r.replyError(env, seam.CodeRouteUnavailable, "The jobs reply could not be encoded.", log)
		}
		return
	}
	if limit > 0 && len(raw) > limit {
		logJobsRead(log, env, arrived, started, rows, len(raw), "reply_too_large", nil)
		r.replyError(env, seam.CodeDAGInvalid, "The DAG reply exceeds its read limit.", log)
		return
	}
	logJobsRead(log, env, arrived, started, rows, len(raw), "ok", nil)
	kind, payload := OutboundWire(KindReply, schema, env.CorrelationID, json.RawMessage(raw))
	r.post(kind, payload, env.CorrelationID)
}

func logJobsRead(log *slog.Logger, env Envelope, arrived, started time.Time, rows, bytes int, outcome string, err error) {
	fields := []any{"module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID,
		"wait_ms", started.Sub(arrived).Milliseconds(), "serve_ms", time.Since(started).Milliseconds(),
		"rows", rows, "payload_bytes", bytes, "outcome", outcome}
	if err != nil {
		fields = append(fields, "code", typedCode(err, seam.CodeRouteUnavailable))
	}
	log.Debug("jobs bridge read served", fields...)
}
