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
	schemaTable[KindQuery][seam.RunArtifactsQuerySchema] = struct{}{}
	schemaTable[KindReply][seam.RunArtifactsQuerySchema] = struct{}{}
	schemaTable[KindCommand][seam.RunArtifactsOpenSchema] = struct{}{}
	schemaTable[KindReply][seam.RunArtifactsOpenSchema] = struct{}{}
}

func (r *Router) routeRunArtifacts(env Envelope, deps Deps, log *slog.Logger) {
	if deps.RunArtifacts == nil || deps.Endpoint == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Run artifact authority is unavailable.", log)
		return
	}
	var query seam.RunArtifactsQuery
	var command seam.RunArtifactsOpenCommand
	var target any = &query
	// A catalog read is a state query and answers from the catalog already
	// built unless a source moved (internal/runartifacts/catalog_parts.go), so
	// it belongs on the diagnostic lane; opening a file is a command.
	lane := seam.LaneDiagnostic
	if env.SchemaVersion == seam.RunArtifactsOpenSchema {
		target = &command
		lane = seam.LaneCommand
	}
	decoder := json.NewDecoder(bytes.NewReader(env.Payload))
	decoder.DisallowUnknownFields()
	if decoder.Decode(target) != nil || decoder.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeProtocolUnqualified, "Malformed run artifact request.", log)
		return
	}
	endpoint := *deps.Endpoint
	runID := query.RunID
	action := "query"
	if env.SchemaVersion == seam.RunArtifactsOpenSchema {
		runID = command.RunID
		action = string(command.Action)
	}
	ok, rejection := deps.Lanes.SubmitRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		started := time.Now()
		var reply any
		var err error
		if env.SchemaVersion == seam.RunArtifactsOpenSchema {
			reply, err = deps.RunArtifacts.OpenRunArtifact(ctx, endpoint, command)
		} else {
			reply, err = deps.RunArtifacts.QueryRunArtifacts(ctx, endpoint, query)
		}
		if err != nil {
			log.Warn("run artifact request failed", runArtifactFailureAttrs(runID, action, command, err)...)
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			return
		}
		// An Open or diff is an operator action and always leaves a receipt; a
		// catalog read reports itself (run artifact catalog read), at INFO
		// only when slow, so a page reading on every push does not fill the log.
		level := slog.LevelInfo
		if action == "query" {
			level = slog.LevelDebug
		}
		log.Log(ctx, level, "run artifact request replied", "run_id", runID, "action", action, "refresh", query.Refresh, "duration_ms", time.Since(started).Milliseconds())
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func runArtifactFailureAttrs(runID seam.OpaqueID, action string, command seam.RunArtifactsOpenCommand, err error) []any {
	attrs := []any{"run_id", runID, "action", action, "command_id", command.CommandID, "error_type", fmt.Sprintf("%T", err)}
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
