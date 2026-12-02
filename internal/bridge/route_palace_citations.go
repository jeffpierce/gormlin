package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaPalaceCitationsQuery = seam.SchemaPalaceCitationsQuery

const (
	palaceCitationsMaxRequestBytes = 64 << 10
	palaceCitationsMaxReplyBytes   = 256 << 10
)

func init() {
	schemaTable[KindQuery][SchemaPalaceCitationsQuery] = struct{}{}
	schemaTable[KindReply][SchemaPalaceCitationsQuery] = struct{}{}
}

// The bridge decodes the one canonical request shape; semantic scope, action
// and limit validation belong to the citation service.
func decodePalaceCitations(raw []byte) (seam.PalaceCitationsQuery, error) {
	var query seam.PalaceCitationsQuery
	if len(raw) > palaceCitationsMaxRequestBytes {
		return query, errors.New("Palace citation request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&query); err != nil {
		return query, errors.New("Palace citation request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return query, errors.New("Palace citation request contains trailing JSON.")
	}
	return query, nil
}

func (r *Router) routePalaceCitations(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceCitations == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Memory Bank citations are unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		ctx, cancel := context.WithCancel(ctx)
		defer cancel()
		query, err := decodePalaceCitations(env.Payload)
		if err != nil {
			r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
			return
		}
		reply, err := deps.PalaceCitations.QueryCitations(ctx, query)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				r.replyError(env, seam.CodeCancelled, "Palace citation query was cancelled.", log)
			} else if errors.Is(err, context.DeadlineExceeded) {
				r.replyError(env, seam.CodeRouteUnavailable, "Palace citation query timed out; retry the query.", log)
			} else {
				r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			}
			return
		}
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				r.replyError(env, seam.CodeRouteUnavailable, "Palace citation query timed out; retry the query.", log)
			} else {
				r.replyError(env, seam.CodeCancelled, "Palace citation query was cancelled.", log)
			}
			return
		}
		encoded, err := json.Marshal(reply)
		if err != nil {
			r.replyError(env, seam.CodeProtocolUnqualified, "Palace citation result could not be encoded.", log)
			return
		}
		if len(encoded) > palaceCitationsMaxReplyBytes {
			r.replyErrorCauseDetail(env, seam.CodeCitationSizeLimit, "Palace citation result exceeds the allowed size; use a smaller page or scope.", seam.RefusalRequestTooLarge, "citation_result_size_limit", log)
			return
		}
		// The service owns the INFO summary; the bridge adds wire detail.
		log.Debug("bridge: Palace citations completed", "module", string(seam.ModulePalaceCitations),
			"correlation_id", env.CorrelationID, "action", query.Action, "scope", reply.Scope,
			"freshness", reply.Freshness, "returned_bytes", len(encoded))
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
