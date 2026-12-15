package bridge

import (
	"encoding/json"
	"errors"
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

// A Jobs/DAG read is routine at Debug, which the live log does not keep: the panel polls on every
// push (hundreds of reads in ten minutes). A read that failed, took long or carried a lot is the
// one worth reading afterwards, so it is logged at Info with its cause (slow_read_ms and
// large_read_bytes name the threshold that fired).
const (
	slowJobsReadMS     = 250
	largeJobsReadBytes = 256 << 10
)

func logJobsRead(log *slog.Logger, env Envelope, arrived, started time.Time, rows, bytes int, outcome string, err error) {
	wait, serve := started.Sub(arrived).Milliseconds(), time.Since(started).Milliseconds()
	fields := []any{"module", "bridge", "schema", env.SchemaVersion, "correlation_id", env.CorrelationID,
		"wait_ms", wait, "serve_ms", serve, "elapsed_ms", wait + serve,
		"rows", rows, "payload_bytes", bytes, "outcome", outcome}
	if err != nil {
		fields = append(fields, "code", typedCode(err, seam.CodeRouteUnavailable), "error", err.Error())
		// The reply carries only the public message; the cause names which
		// check refused (2026-12-08: projection_owner_or_bound was invisible).
		var typed seam.TypedError
		if errors.As(err, &typed) && typed.UnderlyingCause.Type != "" {
			fields = append(fields, "cause_source", typed.UnderlyingCause.Source, "cause_type", typed.UnderlyingCause.Type)
		}
		var unwired unwiredRouteOwner
		if errors.As(err, &unwired) {
			fields = append(fields, "receipt", true)
		}
	}
	switch {
	case outcome != "ok":
		log.Warn("jobs bridge read failed", fields...)
	case wait+serve >= slowJobsReadMS:
		log.Info("jobs bridge read served", append(fields, "cause", "slow_read_ms")...)
	case bytes >= largeJobsReadBytes:
		log.Info("jobs bridge read served", append(fields, "cause", "large_read_bytes")...)
	default:
		log.Debug("jobs bridge read served", fields...)
	}
}
