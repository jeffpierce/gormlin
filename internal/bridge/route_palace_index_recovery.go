package bridge

import (
	"context"
	"errors"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPalaceIndexRecovery       = seam.SchemaPalaceIndexRecovery
	SchemaPalaceIndexReplayRecorded = seam.SchemaPalaceIndexReplayRecorded
)

func init() {
	schemaTable[KindQuery][SchemaPalaceIndexRecovery] = struct{}{}
	schemaTable[KindReply][SchemaPalaceIndexRecovery] = struct{}{}
	schemaTable[KindCommand][SchemaPalaceIndexReplayRecorded] = struct{}{}
	schemaTable[KindReply][SchemaPalaceIndexReplayRecorded] = struct{}{}
}

// This bridge-only surface is available to the operator, not mounted as a
// Palace tool. A replay request cannot invoke the ordinary mutation methods.
func (r *Router) routePalaceIndexRecovery(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceIndexRecovery == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Saved index command recovery is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(lane, env, func(ctx context.Context) {
		var body any
		var err error
		switch env.SchemaVersion {
		case SchemaPalaceIndexRecovery:
			var query seam.PalaceIndexRecoveryQuery
			err = decodePalaceIndex(env.Payload, &query)
			if err == nil {
				body, err = deps.PalaceIndexRecovery.ReadRecordedIndexCommands(ctx, query)
			}
		case SchemaPalaceIndexReplayRecorded:
			var request seam.PalaceIndexRecordedReplay
			err = decodePalaceIndex(env.Payload, &request)
			if err == nil {
				body, err = deps.PalaceIndexRecovery.ReplayRecordedIndexCommand(ctx, request)
			}
		default:
			err = errors.New("unknown saved index command schema")
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				r.replyError(env, seam.CodeCancelled, "Saved index command recovery was cancelled. Refresh to inspect the current state.", log)
				return
			}
			r.replyError(env, typedCode(err, seam.CodeProtocolUnqualified), err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
