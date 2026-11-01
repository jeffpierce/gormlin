package bridge

// route_palace_similarity.go — the two bridge queries
// contracts/catalog/palace-similarity.v1.md names as consumers:
// "Bridge queries gormlin.palace.similarity.neighbors.v1 and .stats.v1 and agent
// tool `palace_similarity` with the same two actions call the same port. Strict
// JSON decoding, bounded payloads, explicit catalog-qualified database names, no
// implicit default target, no command_id because there is no command."
//
// W-native; no quarry provenance. Reference only: the quarry's
// internal/bridge/handlers/palace/similarity_handler.go answered the same two
// shapes against an engine it resolved from an implicit default, which is the one
// thing r52 forbids; nothing is carried from it.
//
// Three rules of the established route-table pattern (router_routes.go plus one
// route file per surface) are load-bearing here:
//
//   - BOTH VERBS ARE QUERIES AND NEITHER IS A COMMAND. The contract says
//     "PalaceSimilarityService is query-only" and "no command_id because there is
//     no command", and the projection "writes nothing: no edge, no memory field,
//     no receipt, no file, no access counter". So both schemas are registered for
//     KindQuery and KindReply and deliberately NOT for KindCommand: a
//     command-shaped similarity request is refused by the allowlist before any
//     route sees it, rather than by a route that would have to explain why a read
//     arrived on the write lane.
//   - This edge validates SHAPE only: the request bound, unknown fields and
//     trailing JSON. Every semantic rule — the positive memory_id, the 1..100
//     limit, the finite min_score, the freshness vocabulary, the
//     catalogued-database requirement, the 8,000-vector cap — is stated once by
//     internal/palace under that contract, and its typed code and cause are what
//     reach the page. A second copy here would be a second definition that can
//     drift, and a refusal whose cause is this boundary's guess instead of the
//     projection's fact.
//   - A NIL SERVICE REFUSES AND NEVER ANSWERS AN EMPTY NEIGHBORHOOD. "An absent,
//     unreadable or catalog-mismatched database is projection_unavailable and
//     never an empty neighborhood: no caller may conclude 'no similar memories'
//     from a snapshot that failed to load." An unwired host is the same shape of
//     mistake one level further out, so it is classified capability-not-wired
//     rather than served as zero records.
//
// cause_type (contracts/catalog/wire-contract.v1.md, "Refusal cause vocabulary"):
// this boundary classifies the refusals IT owns — a malformed payload is
// malformed-request, an unwired capability is capability-not-wired — and for a
// service refusal it uses replyTypedError, which prefers the producer's own
// classification and otherwise falls back to the code table. Nothing here invents
// a cause from the projection's free-text underlying_cause.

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
	// SchemaPalaceSimilarityNeighbors reads one source memory's derived
	// neighborhood inside one explicitly named database.
	SchemaPalaceSimilarityNeighbors = "gormlin.palace.similarity.neighbors.v1"
	// SchemaPalaceSimilarityStats reads one database's built counts.
	SchemaPalaceSimilarityStats = "gormlin.palace.similarity.stats.v1"
)

func init() {
	schemaTable[KindQuery][SchemaPalaceSimilarityNeighbors] = struct{}{}
	schemaTable[KindReply][SchemaPalaceSimilarityNeighbors] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceSimilarityStats] = struct{}{}
	schemaTable[KindReply][SchemaPalaceSimilarityStats] = struct{}{}
}

// similarityRequestBound is the shape bound for both payloads. Neither carries a
// list, a body or a vector — a neighbors request is one database name, one memory
// id and five scalars — so 8 KiB is generous for both and small enough that a blob
// is refused before it is parsed.
const similarityRequestBound = 8 << 10

// decodePalaceSimilarityWire is strict decoding at the boundary: request bound
// first, then unknown fields, then trailing JSON. surface names the verb so the
// refusal an operator reads says which request was rejected.
func decodePalaceSimilarityWire(raw []byte, target any, surface string) error {
	if len(raw) > similarityRequestBound {
		return errors.New("Palace " + surface + " request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Palace " + surface + " request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace " + surface + " request contains trailing JSON.")
	}
	return nil
}

// routePalaceSimilarity serves both queries. They share one route because they
// share one service and one lane, and the budget is the same for both because
// either may trigger the same freshness=current rebuild: the contract caps that
// rebuild at 8,000 vectors and 60 seconds, so 2 minutes leaves room for the
// acquire and the publish without letting a wedged projection hold a diagnostic
// lane slot indefinitely.
func (r *Router) routePalaceSimilarity(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceSimilarity == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank similarity is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	stats := env.SchemaVersion == SchemaPalaceSimilarityStats
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		var body any
		var err error
		if stats {
			var request seam.PalaceSimilarityStatsRequest
			if err = decodePalaceSimilarityWire(env.Payload, &request, "similarity stats"); err == nil {
				body, err = deps.PalaceSimilarity.SimilarityStats(ctx, request)
			}
		} else {
			var request seam.PalaceSimilarityNeighborsRequest
			if err = decodePalaceSimilarityWire(env.Payload, &request, "similarity neighbors"); err == nil {
				body, err = deps.PalaceSimilarity.SimilarityNeighbors(ctx, request)
			}
		}
		if err != nil {
			r.refusePalaceSimilarityWire(env, err, log)
			return
		}
		logPalaceSimilarityRead(log, env.SchemaVersion, body)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// refusePalaceSimilarityWire is the one refusal path for both verbs. A decode
// failure is this boundary's own refusal and is classified malformed-request; a
// service refusal keeps the projection's typed code and whatever classification the
// projection set, with ERR-PROTOCOL-UNQUALIFIED as the fallback code because an
// untyped error from a validating stage is a bad request, not a dead transport.
func (r *Router) refusePalaceSimilarityWire(env Envelope, err error, log *slog.Logger) {
	var typed seam.TypedError
	var typedPtr *seam.TypedError
	if !errors.As(err, &typed) && !errors.As(err, &typedPtr) {
		log.Warn("bridge: Palace similarity request refused", "schema", env.SchemaVersion,
			"code", string(seam.CodeProtocolUnqualified), "cause_type", string(seam.RefusalMalformedRequest))
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
		return
	}
	log.Warn("bridge: Palace similarity request refused", "schema", env.SchemaVersion,
		"code", string(typedCode(err, seam.CodeProtocolUnqualified)))
	r.replyTypedError(env, err, seam.CodeProtocolUnqualified, err.Error(), log)
}

// logPalaceSimilarityRead records the provenance and counts an operator needs in
// order to tell a short page from a complete one, and a ready state from a stale
// one, without reading source. Total is exact before paging, which is why it is
// logged beside Returned; config_revision is logged because a policy edit is a
// discard and this is where an operator sees which revision an answer was built
// under. No score, target id or vector component is logged.
func logPalaceSimilarityRead(log *slog.Logger, schema string, body any) {
	switch reply := body.(type) {
	case seam.PalaceSimilarityNeighborsReply:
		log.Info("bridge: Palace similarity neighbors completed", "schema", schema,
			"database", reply.Database, "state", reply.State,
			"generation_sequence", reply.Generation.Sequence, "graph_revision", reply.Generation.GraphRevision,
			"cohort_model", reply.Cohort.Model, "cohort_dimensions", reply.Cohort.Dimensions,
			"config_revision", reply.ConfigRevision, "total", reply.Total, "returned", reply.Returned,
			"cohort_memories", reply.CohortMemories, "other_cohorts", len(reply.OtherCohorts),
			"unrecorded_provenance", reply.UnrecordedProvenance)
	case seam.PalaceSimilarityStatsReply:
		log.Info("bridge: Palace similarity stats completed", "schema", schema,
			"database", reply.Database, "state", reply.State,
			"generation_sequence", reply.Generation.Sequence, "graph_revision", reply.Generation.GraphRevision,
			"cohort_model", reply.Cohort.Model, "config_revision", reply.ConfigRevision,
			"sources", reply.Sources, "records", reply.Records, "reciprocal", reply.Reciprocal,
			"entries", reply.Entries, "approx_bytes", reply.ApproxBytes, "rebuild_millis", reply.RebuildMillis)
	}
}
