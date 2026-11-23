package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"io"
	"log/slog"
	"time"
)

func init() {
	schemaTable[KindQuery][seam.DAGQuerySchema] = struct{}{}
	schemaTable[KindCommand][seam.DAGCreateSchema] = struct{}{}
	schemaTable[KindCommand][seam.DAGControlSchema] = struct{}{}
	schemaTable[KindCommand][seam.DAGHoldRulingSchema] = struct{}{}
	schemaTable[KindReply][seam.DAGHoldMutationSchema] = struct{}{}
	schemaTable[KindReply][seam.DAGSnapshotSchema] = struct{}{}
	schemaTable[KindReply][seam.DAGMutationSchema] = struct{}{}
}
func (r *Router) routeDAG(env Envelope, deps Deps, log *slog.Logger) {
	if deps.DAG == nil || deps.Endpoint == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "DAG execution is unavailable.", log)
		return
	}
	if len(env.Payload) > 1<<20 {
		r.replyError(env, seam.CodeDAGInvalid, "The DAG request exceeds its size limit.", log)
		return
	}
	arrived := time.Now()
	lane := seam.LaneDiagnostic
	submit := deps.Lanes.SubmitRequest
	action := struct{ Action string }{}
	if env.SchemaVersion == seam.DAGCreateSchema {
		lane = seam.LaneCommand
	}
	if env.SchemaVersion == seam.DAGControlSchema || env.SchemaVersion == seam.DAGHoldRulingSchema {
		if json.Unmarshal(env.Payload, &action) != nil {
			r.replyError(env, seam.CodeDAGInvalid, "Malformed DAG control.", log)
			return
		}
		lane = seam.LaneCommand
		switch {
		case action.Action == "cancel" || action.Action == "stop_run" || action.Action == string(seam.DAGActionAcceptAnyway) || action.Action == string(seam.DAGActionCancelTask) || env.SchemaVersion == seam.DAGHoldRulingSchema:
			// The operator takes control: Stop, cancel and the rulings run at once on the control lane,
			// each on its own goroutine, never behind the shared drainer (a send, a goal command, a
			// job cancel, another control). Retry and retry_at admit a child, so they keep the command lane.
			lane = seam.LaneCancel
			submit = deps.Lanes.SubmitRecoveryRequest
		}
	}
	ok, rejection := submit(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		started := time.Now()
		body, err := dagRequest(ctx, env, deps)
		if action.Action != "" {
			log.Info("DAG control served", "module", "bridge", "schema", env.SchemaVersion, "action", action.Action, "correlation_id", env.CorrelationID,
				"waited_ms", started.Sub(arrived).Milliseconds(), "serve_ms", time.Since(started).Milliseconds(), "ok", err == nil)
		}
		if err != nil {
			msg := "The DAG request could not be completed. Refresh its saved state."
			var typed seam.TypedError
			if errors.As(err, &typed) && typed.Message != "" {
				msg = typed.Message
			}
			logRefusalContext(log, "DAG request refused", err, seam.CodeRouteUnavailable, "schema", env.SchemaVersion, "code", typedCode(err, seam.CodeRouteUnavailable))
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, msg, log)
			return
		}
		schema := seam.DAGMutationSchema
		if env.SchemaVersion == seam.DAGHoldRulingSchema {
			schema = seam.DAGHoldMutationSchema
		}
		if env.SchemaVersion == seam.DAGQuerySchema {
			schema = seam.DAGSnapshotSchema
		}
		raw, err := json.Marshal(body)
		if err != nil || len(raw) > 16<<20 {
			r.replyError(env, seam.CodeDAGInvalid, "The DAG reply exceeds its read limit or could not be encoded.", log)
			return
		}
		kind, payload := OutboundWire(KindReply, schema, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
func dagRequest(ctx context.Context, env Envelope, deps Deps) (any, error) {
	decode := func(target any) error {
		d := json.NewDecoder(bytes.NewReader(env.Payload))
		d.DisallowUnknownFields()
		if d.Decode(target) != nil || d.Decode(&struct{}{}) != io.EOF {
			return seam.TypedError{Code: seam.CodeDAGInvalid, Message: "Malformed DAG request."}
		}
		return nil
	}
	switch env.SchemaVersion {
	case seam.DAGHoldRulingSchema:
		if deps.DAGHolds == nil {
			return nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "Worker hold controls are unavailable."}
		}
		var c seam.DAGHoldRulingCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return deps.DAGHolds.RuleHold(ctx, c)
	case seam.DAGQuerySchema:
		var q seam.DAGQuery
		if err := decode(&q); err != nil {
			return nil, err
		}
		q.Endpoint = *deps.Endpoint
		return deps.DAG.QueryDAG(ctx, q)
	case seam.DAGCreateSchema:
		var c seam.DAGCreateCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return deps.DAG.CreateDAG(ctx, c)
	case seam.DAGControlSchema:
		var c seam.DAGTaskCommand
		if err := decode(&c); err != nil {
			return nil, err
		}
		c.Endpoint = *deps.Endpoint
		return deps.DAG.ControlDAG(ctx, c)
	}
	return nil, seam.TypedError{Code: seam.CodeDAGInvalid, Message: "Unsupported DAG request."}
}
