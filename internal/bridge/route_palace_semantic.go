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

const (
	SchemaPalaceSemanticEmbed  = seam.SchemaPalaceSemanticEmbed
	SchemaPalaceSemanticSearch = seam.SchemaPalaceSemanticSearch
)

func init() {
	schemaTable[KindCommand][SchemaPalaceSemanticEmbed] = struct{}{}
	schemaTable[KindReply][SchemaPalaceSemanticEmbed] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceSemanticSearch] = struct{}{}
	schemaTable[KindReply][SchemaPalaceSemanticSearch] = struct{}{}
}

func decodePalaceSemantic(raw []byte, target any) error {
	if len(raw) > 64<<10 {
		return errors.New("Palace semantic request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Palace semantic request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace semantic request contains trailing JSON.")
	}
	return nil
}

func (r *Router) routePalaceSemantic(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceSemantic == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Memory Bank semantic retrieval is unavailable.", log)
		return
	}
	lane := seam.LaneDiagnostic
	if env.Kind == KindCommand {
		lane = seam.LaneCommand
	}
	// Provider calls may take minutes; keep the global lane drainers available.
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(lane, env, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
		defer cancel()
		var body any
		var err error
		switch env.SchemaVersion {
		case SchemaPalaceSemanticEmbed:
			var request seam.PalaceEmbedRequest
			err = decodePalaceSemantic(env.Payload, &request)
			if err == nil {
				body, err = deps.PalaceSemantic.EmbedMemory(ctx, request)
			}
		case SchemaPalaceSemanticSearch:
			var query seam.PalaceSemanticQuery
			err = decodePalaceSemantic(env.Payload, &query)
			if err == nil {
				body, err = deps.PalaceSemantic.SearchMemories(ctx, query)
			}
		default:
			err = errors.New("unknown Palace semantic schema")
		}
		if err != nil {
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				r.replyError(env, seam.CodeCancelled, "The Palace semantic request was cancelled. Refresh to check any committed changes.", log)
				return
			}
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				r.replyError(env, seam.CodeRouteUnavailable, "The Palace semantic request timed out. Refresh to check any committed changes before retrying.", log)
				return
			}
			code := typedCode(err, seam.CodeProtocolUnqualified)
			log.Warn("bridge: Palace semantic refused", "schema", env.SchemaVersion, "code", code)
			r.replyError(env, code, err.Error(), log)
			return
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
