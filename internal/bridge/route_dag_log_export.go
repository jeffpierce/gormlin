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

func init() {
	schemaTable[KindCommand][seam.DAGLogExportSchema] = struct{}{}
	schemaTable[KindReply][seam.DAGLogExportedSchema] = struct{}{}
}

func (r *Router) routeDAGLogExport(env Envelope, deps Deps, log *slog.Logger) {
	if deps.DAGLogs == nil || deps.Endpoint == nil || !validEndpoint(*deps.Endpoint) || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Transition-log export is unavailable.", log)
		return
	}
	if len(env.Payload) > 4096 {
		r.replyError(env, seam.CodeDAGInvalid, "The transition-log export request exceeds its limit.", log)
		return
	}
	var command seam.DAGLogExportCommand
	d := json.NewDecoder(bytes.NewReader(env.Payload))
	d.DisallowUnknownFields()
	if d.Decode(&command) != nil || d.Decode(&struct{}{}) != io.EOF {
		r.replyError(env, seam.CodeDAGInvalid, "Malformed transition-log export request.", log)
		return
	}
	command.Endpoint = *deps.Endpoint
	ok, rejection := deps.Lanes.Submit(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		started := time.Now()
		receipt, err := deps.DAGLogs.ExportDAGLog(ctx, command)
		if err != nil {
			message := "The transition log could not be exported. Retry the same export to check its saved outcome."
			var typed seam.TypedError
			if errors.As(err, &typed) && typed.Message != "" {
				message = typed.Message
			}
			log.Warn("DAG log export refused", "command_id", command.CommandID, "run_id", command.RunID,
				"run_revision", command.ExpectedRunRevision, "code", typedCode(err, seam.CodeRouteUnavailable),
				"duration_ms", time.Since(started).Milliseconds())
			r.replyTypedError(env, err, seam.CodeRouteUnavailable, message, log)
			return
		}
		log.Info("DAG log export replied", "receipt", true, "command_id", receipt.CommandID, "run_id", receipt.RunID,
			"run_revision", receipt.RunRevision, "receipt_id", receipt.ReceiptID, "digest", receipt.Digest,
			"replayed", receipt.Replayed, "duration_ms", time.Since(started).Milliseconds())
		kind, payload := Outbound(KindReply, seam.DAGLogExportedSchema, env.CorrelationID, receipt)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
