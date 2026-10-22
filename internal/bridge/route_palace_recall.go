package bridge

// route_palace_recall.go — the bridge query contracts/catalog/palace-recall.v1.md
// names as a consumer: gormlin.palace.recall.query.v1, decoded strictly into
// internal/seam's PalaceRecall* request shapes and answered by
// seam.PalaceRecallService.
//
// W-native file, no quarry provenance: the quarry has no bridge query for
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
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// SchemaPalaceRecallQuery is the query and reply schema for both recall
// actions.
const SchemaPalaceRecallQuery = "gormlin.palace.recall.query.v1"

// Recall actions carried in the request body.
const (
	PalaceRecallActionSingle = "single"
	PalaceRecallActionMany   = "many"
)

// palaceRecallMaxRequestBytes bounds the payload before any decode. The query
// text itself is bounded at seam.PalaceRecallMaxQueryBytes by the service's
// stage 0; this is the envelope bound that keeps a malformed page from handing
// the decoder an unbounded body.
const palaceRecallMaxRequestBytes = 64 << 10

// palaceRecallRequest is the one wire body both actions share. Action selects
// which seam request is built; Database and Databases are mutually exclusive
// and the service refuses a mismatch rather than guessing.
type palaceRecallRequest struct {
	Action    string   `json:"action"`
	Database  string   `json:"database,omitempty"`
	Databases []string `json:"databases,omitempty"`
	seam.RecallOptions
}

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
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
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
			code := typedCode(err, seam.CodeProtocolUnqualified)
			log.Warn("bridge: Palace recall refused", "schema", env.SchemaVersion, "code", code)
			r.replyError(env, code, err.Error(), log)
			return
		}
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
