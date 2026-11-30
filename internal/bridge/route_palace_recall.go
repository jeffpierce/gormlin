package bridge

// route_palace_recall.go — the palace recall bridge query: gormlin.palace.recall.query.v1, decoded strictly into
// internal/seam's PalaceRecall* request shapes and answered by
// seam.PalaceRecallService.
//
// Gormlin-native file, nothing ported: the earlier implementation had no bridge query for
// recall. It follows route_palace_semantic.go's established pattern exactly —
// one schema registration, a bounded strict decode that refuses unknown and
// trailing fields, one admission lane, and a typed reply.
//
// Both actions travel on the one query schema and are told apart by the
// request's own "action" field, so a consumer needs one schema registration
// rather than two that could drift: action "single" is the
// database_local_single_call scope and "many" is database_global_multi_call.
// Nothing here defaults the database or enumerates the catalog — an absent
// database is a refusal from the service's own stage 0.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SchemaPalaceRecallQuery is the query and reply schema for both recall
// actions.
const SchemaPalaceRecallQuery = seam.SchemaPalaceRecallQuery

// Recall actions carried in the request body.
const (
	PalaceRecallActionSingle = seam.PalaceRecallActionSingle
	PalaceRecallActionMany   = seam.PalaceRecallActionMany
)

// palaceRecallMaxRequestBytes bounds the payload before any decode. The query
// text itself is bounded at seam.PalaceRecallMaxQueryBytes by the service's
// stage 0; this is the envelope bound that keeps a malformed page from handing
// the decoder an unbounded body.
const palaceRecallMaxRequestBytes = 64 << 10

// palaceRecallRequest is the one wire body both actions share. Action selects
// which seam request is built; Database and Databases are mutually exclusive
// and the service refuses a mismatch rather than guessing.
type palaceRecallRequest = seam.PalaceRecallRequest

func init() {
	schemaTable[KindQuery][SchemaPalaceRecallQuery] = struct{}{}
	schemaTable[KindReply][SchemaPalaceRecallQuery] = struct{}{}
}

func decodePalaceRecall(raw []byte) (palaceRecallRequest, error) {
	var request palaceRecallRequest
	if len(raw) > palaceRecallMaxRequestBytes {
		return request, errors.New("Palace recall request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return request, errors.New("Palace recall request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return request, errors.New("Palace recall request contains trailing JSON.")
	}
	switch request.Action {
	case PalaceRecallActionSingle:
		if request.Database == "" || len(request.Databases) > 0 {
			return request, errors.New("A single-database recall names exactly one database.")
		}
	case PalaceRecallActionMany:
		if len(request.Databases) == 0 || request.Database != "" {
			return request, errors.New("A multi-database recall names its databases explicitly.")
		}
	default:
		return request, errors.New("Palace recall action must be single or many.")
	}
	return request, nil
}

func (r *Router) routePalaceRecall(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceRecall == nil || deps.Lanes == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Memory Bank recall is unavailable.", log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		request, err := decodePalaceRecall(env.Payload)
		var body any
		if err == nil {
			switch request.Action {
			case PalaceRecallActionSingle:
				body, err = deps.PalaceRecall.RecallSingle(ctx, seam.PalaceRecallSingleRequest{
					Database: request.Database, RecallOptions: request.RecallOptions})
			default:
				body, err = deps.PalaceRecall.RecallMany(ctx, seam.PalaceRecallManyRequest{
					Databases: request.Databases, RecallOptions: request.RecallOptions})
			}
		}
		if err != nil {
			// The recall service surfaces the caller's own cancellation as
			// context.Canceled (internal/palace/recall_failure.go), which carries no
			// seam.TypedError: without this check the page read the query as
			// ERR-PROTOCOL-UNQUALIFIED (senior re-review of 3707bd181, low). The
			// semantic route already answers cancellation this way.
			if errors.Is(err, context.Canceled) || errors.Is(ctx.Err(), context.Canceled) {
				log.Info("bridge: Palace recall cancelled", "schema", env.SchemaVersion, "cause", "caller_cancelled")
				r.replyError(env, seam.CodeCancelled, "The Palace recall request was cancelled.", log)
				return
			}
			code := typedCode(err, seam.CodeProtocolUnqualified)
			log.Warn("bridge: Palace recall refused", "schema", env.SchemaVersion, "code", code)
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
