package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	SchemaPalaceSimilarityNeighbors = seam.SchemaPalaceSimilarityNeighbors
	SchemaPalaceSimilarityStats     = seam.SchemaPalaceSimilarityStats
	SchemaPalaceSimilarityTask      = seam.SchemaPalaceSimilarityTask
)

func init() {
	for _, schema := range []string{SchemaPalaceSimilarityNeighbors, SchemaPalaceSimilarityStats} {
		schemaTable[KindQuery][schema] = struct{}{}
		schemaTable[KindReply][schema] = struct{}{}
	}
	schemaTable[KindQuery][SchemaPalaceSimilarityTask] = struct{}{}
	schemaTable[KindCommand][SchemaPalaceSimilarityTask] = struct{}{}
	schemaTable[KindReply][SchemaPalaceSimilarityTask] = struct{}{}
}

func (r *Router) routePalaceSimilarity(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceSimilarity == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable, "Memory Bank similarity is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	if env.SchemaVersion == SchemaPalaceSimilarityTask {
		r.routePalaceSimilarityTask(env, deps, log)
		return
	}
	// Ordinary queries retain their existing synchronous port semantics. They
	// run outside shared drainers and inherit the request epoch, without a work deadline.
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneDiagnostic, env, func(ctx context.Context) {
		var result any
		var err error
		if env.SchemaVersion == SchemaPalaceSimilarityNeighbors {
			var q seam.PalaceSimilarityNeighborsRequest
			err = decodePalaceSemantic(env.Payload, &q)
			if err != nil {
				r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
				return
			}
			if err == nil {
				result, err = deps.PalaceSimilarity.SimilarityNeighbors(ctx, q)
			}
		} else {
			var q seam.PalaceSimilarityStatsRequest
			err = decodePalaceSemantic(env.Payload, &q)
			if err != nil {
				r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
				return
			}
			if err == nil {
				result, err = deps.PalaceSimilarity.SimilarityStats(ctx, q)
			}
		}
		if err != nil {
			if ctx.Err() != nil {
				err = ctx.Err()
			}
			r.similarityError(env, err, log)
			return
		}
		r.similarityReply(env, result, log)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

func (r *Router) routePalaceSimilarityTask(env Envelope, deps Deps, log *slog.Logger) {
	var q seam.PalaceSimilarityTaskRequest
	if err := decodePalaceSemantic(env.Payload, &q); err != nil || !validSimilarityTask(q, env.Kind) {
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, "The similarity operation request is invalid.", seam.RefusalMalformedRequest, log)
		return
	}
	owner := r.taskOwner()
	if q.Action != "start" {
		lane := seam.LaneDiagnostic
		if q.Action != "read" {
			lane = seam.LaneCancel
		}
		ok, rejection := deps.Lanes.SubmitRequest(lane, env, func(context.Context) {
			result, found := owner.observe(q.OperationID, q.Action)
			if !found {
				r.replyError(env, seam.CodeRouteUnavailable, "Similarity operation is unavailable or its result expired. Run it again.", log)
				return
			}
			r.similarityReply(env, result, log)
		})
		if !ok {
			r.replyRejection(env, rejection, log)
		}
		return
	}
	env = deps.Lanes.captureRequest(env)
	item, ctx, reserved := owner.reserve(env.admission.ctx, q.OperationID)
	if !reserved {
		r.replyError(env, seam.CodeProtocolUnqualified, "That similarity operation identity is already in use.", log)
		return
	}
	env.cancelCleanup = func() { owner.finish(q.OperationID, item, nil, nil, context.Canceled) }
	ok, rejection := deps.Lanes.SubmitRecoveryRequest(seam.LaneDiagnostic, env, func(context.Context) {
		var n *seam.PalaceSimilarityNeighborsReply
		var s *seam.PalaceSimilarityStatsReply
		var err error
		if q.Neighbors != nil {
			var result seam.PalaceSimilarityNeighborsReply
			result, err = deps.PalaceSimilarity.SimilarityNeighbors(ctx, *q.Neighbors)
			n = &result
		} else {
			var result seam.PalaceSimilarityStatsReply
			result, err = deps.PalaceSimilarity.SimilarityStats(ctx, *q.Stats)
			s = &result
		}
		if err != nil && ctx.Err() != nil {
			err = ctx.Err()
		}
		owner.finish(q.OperationID, item, n, s, err)
	})
	if !ok {
		owner.retire(q.OperationID, item)
		r.replyRejection(env, rejection, log)
		return
	}
	r.similarityReply(env, seam.PalaceSimilarityTaskReply{OperationID: q.OperationID, State: "working"}, log)
}

func validSimilarityTask(q seam.PalaceSimilarityTaskRequest, kind Kind) bool {
	if q.OperationID == "" || strings.TrimSpace(q.OperationID) != q.OperationID || len(q.OperationID) > 128 || !utf8.ValidString(q.OperationID) {
		return false
	}
	if q.Action == "start" {
		return kind == KindCommand && (q.Neighbors != nil) != (q.Stats != nil)
	}
	if q.Neighbors != nil || q.Stats != nil {
		return false
	}
	return q.Action == "read" && kind == KindQuery || (q.Action == "stop" || q.Action == "release") && kind == KindCommand
}

func (r *Router) similarityError(env Envelope, err error, log *slog.Logger) {
	if errors.Is(err, context.Canceled) {
		r.replyError(env, seam.CodeCancelled, "Similarity calculation was cancelled.", log)
		return
	}
	r.replyTypedError(env, err, seam.CodeRouteUnavailable, "Similarity calculation could not be completed.", log)
}

func (r *Router) similarityReply(env Envelope, result any, log *slog.Logger) {
	data, err := json.Marshal(result)
	if err != nil || len(data) > 256<<10 {
		r.replyError(env, seam.CodeRouteUnavailable, "Similarity result could not be encoded or exceeds the reply limit.", log)
		return
	}
	kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, result)
	r.post(kind, payload, env.CorrelationID)
}
