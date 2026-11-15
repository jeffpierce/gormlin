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

const SchemaPalaceBootstrap = seam.SchemaPalaceBootstrap

const (
	palaceBootstrapMaxRequestBytes = 64 << 10
	palaceBootstrapMaxReplyBytes   = seam.PalaceBootstrapMaxReplyBytes
)

func init() {
	schemaTable[KindQuery][SchemaPalaceBootstrap] = struct{}{}
	schemaTable[KindReply][SchemaPalaceBootstrap] = struct{}{}
}

// The bridge decodes the one canonical request shape; semantic scope, action
// and limit validation belong to the bootstrap service.
func decodePalaceBootstrapWire(raw []byte) (seam.PalaceBootstrapRequest, error) {
	var query seam.PalaceBootstrapRequest
	if len(raw) > palaceBootstrapMaxRequestBytes {
		return query, errors.New("Palace bootstrap request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&query); err != nil {
		return query, errors.New("Palace bootstrap request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return query, errors.New("Palace bootstrap request contains trailing JSON.")
	}
	return query, nil
}

func (r *Router) routePalaceBootstrap(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceBootstrap == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Memory Bank bootstraps are unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.SubmitRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		query, err := decodePalaceBootstrapWire(env.Payload)
		if err != nil {
			r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
			return
		}
		reply, err := deps.PalaceBootstrap.Bootstrap(ctx, query)
		if err != nil {
			if errors.Is(err, context.Canceled) {
				r.replyError(env, seam.CodeCancelled, "Palace bootstrap query was cancelled.", log)
			} else if errors.Is(err, context.DeadlineExceeded) {
				r.replyError(env, seam.CodeRouteUnavailable, "Palace bootstrap query timed out; retry the query.", log)
			} else {
				r.replyTypedError(env, err, seam.CodeRouteUnavailable, err.Error(), log)
			}
			return
		}
		if err := ctx.Err(); err != nil {
			if errors.Is(err, context.DeadlineExceeded) {
				r.replyError(env, seam.CodeRouteUnavailable, "Palace bootstrap query timed out; retry the query.", log)
			} else {
				r.replyError(env, seam.CodeCancelled, "Palace bootstrap query was cancelled.", log)
			}
			return
		}
		reply = seam.WithMissingPalaceBootstrapRoles(reply)
		encoded, err := json.Marshal(reply)
		if err != nil || len(encoded) > palaceBootstrapMaxReplyBytes {
			r.replyError(env, seam.CodeRouteUnavailable, "Palace bootstrap result exceeds the allowed size or could not be encoded; narrow the query and retry.", log)
			return
		}
		log.Info("bridge: Palace bootstraps completed", "module", string(seam.ModulePalace),
			"correlation_id", env.CorrelationID, "profile", reply.Profile, "scope", reply.Scope,
			"complete", reply.Complete, "returned_bytes", len(encoded))
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}
