package bridge

// route_palace_citations.go — the one bridge query
// contracts/catalog/palace-citations.v1.md names as a consumer: "Bridge schema
// gormlin.palace.citations.query.v1 is a query, never a command."
//
// W-native; no quarry provenance, and there is little to reference: the quarry
// answered citation reads only through its MCP tool over an engine it resolved
// from an implicit default, which is the one thing r52 forbids; nothing is carried
// from it.
//
// FOUR RULES DECIDE THE SHAPE OF THIS FILE.
//
//   - IT IS A QUERY AND NEVER A COMMAND. "The projection owns no bytes. Nothing
//     here enters snapshotData, no gob field is added, no schema is bumped, and
//     there is no citation write path, repair or edge mutation in this contract."
//     So the schema is registered for KindQuery and KindReply and deliberately NOT
//     for KindCommand: a command-shaped citations request is refused by the
//     allowlist before any route sees it, rather than by a route that would have to
//     explain why a read arrived on the write lane. `drift` is the sharpest case —
//     it reports a desired-versus-stored diff with `applied` always false, so it
//     looks like a repair preview and is a read.
//   - THIS EDGE VALIDATES SHAPE ONLY: the request bound, unknown fields and
//     trailing JSON. Every semantic rule — the 1..16 explicit catalogued scope, the
//     positive memory id, the 50/100 limit, the unknown-action refusal, the
//     resolved/dangling/out_of_scope classification — is stated once by
//     internal/palace under that contract, and its typed code and cause are what
//     reach the page. A second copy here would be a second definition that can
//     drift, and a refusal whose cause is this boundary's guess instead of the
//     projection's fact.
//   - THE PER-ACTION FIELD PARTITION IS NOT REPEATED HERE, AND THE ASYMMETRY IS
//     DELIBERATE AND REPORTED. internal/seam/palace_citations.go declares ONE query
//     struct carrying every action's fields (unlike palace_similarity.go, which has
//     a request struct per action), and internal/palace refuses no field for
//     belonging to another action — citation_service.go's `stats` simply never reads
//     Database, MemoryID or IncludeArchived. The bridge query's declared payload IS
//     that one struct, so this edge decodes it whole: "unknown and trailing fields
//     rejected" is measured against the shape the schema declares. The agent tool's
//     leaf (internal/tools/palacecitations/request.go) DOES partition, because it
//     can tell a calling model which action a misplaced field belongs to and that is
//     worth something at that surface. Neither consumer can refuse a cross-action
//     field without inventing a second definition of the partition, which is why
//     only the leaf that gains from it carries one. The durable home is a per-action
//     request struct in internal/seam or a refusal in the projection; both are the
//     seam/projection owner's, and it is reported as such rather than decided here.
//   - A NIL SERVICE REFUSES AND NEVER ANSWERS AN EMPTY POSTING SET. "This
//     projection never concludes 'no citations' from a snapshot that failed to load,
//     and an empty success is distinct from unavailable." An unwired host is the same
//     shape of mistake one level further out, so it is classified
//     capability-not-wired rather than served as zero postings.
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

// SchemaPalaceCitationsQuery answers all four citation actions — forward,
// backlinks, stats and drift — because the contract names one schema and puts the
// action in the payload, and because they are one service method reading one
// built projection.
const SchemaPalaceCitationsQuery = "gormlin.palace.citations.query.v1"

func init() {
	schemaTable[KindQuery][SchemaPalaceCitationsQuery] = struct{}{}
	schemaTable[KindReply][SchemaPalaceCitationsQuery] = struct{}{}
}

// citationsRequestBound is the shape bound for the payload. The largest request is
// a scope of 16 database names plus one database name, one memory id and two
// scalars, so 8 KiB is generous and small enough that a blob is refused before it
// is parsed.
const citationsRequestBound = 8 << 10

// palaceCitationsBudget is one citations read's deadline. A read may rebuild the
// whole projection over the caller's ViewSet — up to 16 databases, whole-view and
// deterministic, within the seam's 2,000,000-entry bound — so the budget is
// generous; it bounds the lane slot so a wedged projection cannot hold a diagnostic
// slot indefinitely, and it is not a performance expectation.
const palaceCitationsBudget = 2 * time.Minute

// decodePalaceCitationsWire is strict decoding at the boundary: request bound
// first, then unknown fields, then trailing JSON.
func decodePalaceCitationsWire(raw []byte, target any) error {
	if len(raw) > citationsRequestBound {
		return errors.New("Palace citations request exceeds the allowed size.")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("Palace citations request fields are invalid.")
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return errors.New("Palace citations request contains trailing JSON.")
	}
	return nil
}

// routePalaceCitations serves the one query for all four actions. The action is
// dispatched by the projection, not here: it is one service method, so there is no
// verb for this boundary to choose between and the unknown-action refusal stays the
// projection's own (citation_service.go's citation_action_unknown).
func (r *Router) routePalaceCitations(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceCitations == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank citations are unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, palaceCitationsBudget)
		defer cancel()
		var query seam.PalaceCitationsQuery
		if err := decodePalaceCitationsWire(env.Payload, &query); err != nil {
			r.refusePalaceCitationsWire(env, err, log)
			return
		}
		reply, err := deps.PalaceCitations.QueryCitations(ctx, query)
		if err != nil {
			r.refusePalaceCitationsWire(env, err, log)
			return
		}
		logPalaceCitationsRead(log, env.SchemaVersion, reply)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, reply)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// refusePalaceCitationsWire is the one refusal path. A decode failure is this
// boundary's own refusal and is classified malformed-request; a service refusal
// keeps the projection's typed code and whatever classification the projection
// set, with ERR-PROTOCOL-UNQUALIFIED as the fallback code because an untyped error
// from a validating stage is a bad request, not a dead transport.
func (r *Router) refusePalaceCitationsWire(env Envelope, err error, log *slog.Logger) {
	var typed seam.TypedError
	var typedPtr *seam.TypedError
	if !errors.As(err, &typed) && !errors.As(err, &typedPtr) {
		log.Warn("bridge: Palace citations request refused", "schema", env.SchemaVersion,
			"code", string(seam.CodeProtocolUnqualified), "cause_type", string(seam.RefusalMalformedRequest))
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
		return
	}
	log.Warn("bridge: Palace citations request refused", "schema", env.SchemaVersion,
		"code", string(typedCode(err, seam.CodeProtocolUnqualified)))
	r.replyTypedError(env, err, seam.CodeProtocolUnqualified, err.Error(), log)
}

// logPalaceCitationsRead records the provenance and counts an operator needs in
// order to tell a short page from a complete one, and a scoped answer from a
// palace-wide one, without reading source. visible_total is the complete visible
// count and is logged beside the returned page for exactly that reason; scope and
// the generation count are logged because "every conclusion carries its exact
// scope, so a scoped answer is never read as a palace-wide one". No subject,
// content, keyword, reference body or vector is logged; the counts are the
// projection's own fields, none recomputed here.
func logPalaceCitationsRead(log *slog.Logger, schema string, reply seam.PalaceCitationsReply) {
	args := []any{"schema", schema, "action", reply.Action, "scope", reply.Scope,
		"freshness", reply.Freshness, "generations", len(reply.Generations),
		"visible_total", reply.VisibleTotal,
		"returned", len(reply.Forward) + len(reply.Backlinks)}
	if stats := reply.Stats; stats != nil {
		args = append(args, "sources", stats.Sources, "targets", stats.Targets,
			"postings", stats.Postings, "cross_db", stats.CrossDB, "dangling", stats.Dangling,
			"out_of_scope", stats.OutOfScope, "self_refs_skipped", stats.SelfRefsSkipped,
			"archived_sources", stats.ArchivedSources, "quarantined", stats.Quarantined)
	}
	if len(reply.Drift) > 0 {
		// Per-entry, because a drift reply carries one entry per requested database
		// plus one cross-database entry, and a repair (owned elsewhere, later) needs to
		// know which database each posting belongs to. stored_unavailable is logged
		// because ruling 12 forbids fabricating Missing/Extra against an assumed-empty
		// store, and this flag is how an operator sees that the cross entry's two empty
		// lists mean "not read" rather than "no drift".
		var missing, extra int
		for _, drift := range reply.Drift {
			missing += len(drift.Missing)
			extra += len(drift.Extra)
			args = append(args, "drift_"+driftLabel(drift.Database)+"_missing", len(drift.Missing),
				"drift_"+driftLabel(drift.Database)+"_extra", len(drift.Extra),
				"drift_"+driftLabel(drift.Database)+"_stored_unavailable", drift.StoredUnavailable)
		}
		args = append(args, "drift_entries", len(reply.Drift), "drift_missing", missing,
			"drift_extra", extra, "applied", false)
	}
	log.Info("bridge: Palace citations read completed", args...)
}

// driftLabel names the cross-database drift entry, whose Database is "" by design.
// Without it the two kinds of entry would log under the same key and an operator
// could not tell a per-database diff from the cross-database one.
func driftLabel(database string) string {
	if database == "" {
		return "cross"
	}
	return database
}
