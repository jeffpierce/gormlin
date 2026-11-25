package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func init() {
	schemaTable[KindQuery][seam.DAGRunSummariesQuerySchema] = struct{}{}
	schemaTable[KindReply][seam.DAGRunSummariesPageSchema] = struct{}{}
}

func (r *Router) routeDAGRunSummaries(env Envelope, deps Deps, log *slog.Logger) {
	reader, available := deps.DAG.(seam.DAGRunSummariesReader)
	if !available || deps.Endpoint == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "DAG run summaries are unavailable.", log)
		return
	}
	var q seam.DAGRunSummariesQuery
	d := json.NewDecoder(bytes.NewReader(env.Payload))
	d.DisallowUnknownFields()
	if len(env.Payload) > 1<<10 || d.Decode(&q) != nil || d.Decode(&struct{}{}) != io.EOF || q.BeforeSequence < 0 {
		r.replyError(env, seam.CodeDAGInvalid, "Malformed DAG run summary query.", log)
		return
	}
	q.Endpoint = *deps.Endpoint
	arrived := time.Now()
	ok, rejection := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		started := time.Now()
		page, err := reader.QueryDAGRunSummaries(ctx, q)
		if err != nil {
			logJobsRead(log, env, arrived, started, 0, 0, "read_failed", err)
			logRefusalContext(log, "DAG run summary query refused", err, seam.CodeRouteUnavailable, "correlation_id", env.CorrelationID)
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, "The host could not read DAG run summaries.", log)
			return
		}
		// The published projection read opens no run bodies. The legacy registry
		// may already be warm, so its body-open count is not known at this seam.
		fields := []any{"module", "dag", "correlation_id", env.CorrelationID,
			"before_sequence", q.BeforeSequence, "before_run_id", q.BeforeRunID, "state", page.State, "cause", page.Cause,
			"rows", len(page.Runs), "authority_fallback", page.AuthorityFallback,
			"elapsed_ms", time.Since(started).Milliseconds()}
		if page.AuthorityFallback || page.State == seam.DAGRunSummariesIncomplete {
			fields = append(fields, "body_opens_known", false)
		} else {
			fields = append(fields, "body_opens", 0)
		}
		// Not-ready pages and slow reads are the ones to find in the log afterwards.
		if page.State != seam.DAGRunSummariesReady || page.AuthorityFallback || time.Since(started).Milliseconds() >= slowJobsReadMS {
			log.Info("dag run summary served", fields...)
		} else {
			log.Debug("dag run summary served", fields...)
		}
		r.replyJobsRead(env, log, arrived, started, seam.DAGRunSummariesPageSchema, page, len(page.Runs), 1<<20)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
