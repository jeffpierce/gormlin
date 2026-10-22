package bridge

// route_palace_crosslink.go — the transport edge for the three crosslink verbs
// contracts/catalog/palace-crosslink.v1.md "Query, follow and face" names:
// "Bridge queries are gormlin.palace.crosslink.query.v1,
// gormlin.palace.crosslink.follow.v1, gormlin.palace.graph.context.v1 and
// gormlin.palace.graph.expand.v1; the command is
// gormlin.palace.crosslink.mutate.v1." The two graph verbs are
// route_palace_graph_context.go, split at the schema-family boundary for
// CLAUDE.md's 300-line bound; this file carries the three crosslink verbs.
//
// W-native; no quarry provenance. Reference only: the quarry had no bridge at all
// for cross-database edges.
//
// It follows the route-table pattern step B established (router_routes.go plus one
// route file per surface), and three rules of that pattern are load-bearing here:
//
//   - The read half and the write half are separate Deps fields, because they are
//     separate authorities: the reader acquires ViewSets, the Store is the ONE
//     writer of crosslink bytes. A host with the reader and no writer refuses the
//     mutation and answers both reads, and the reverse — never one refusal for
//     both.
//   - mutate is registered for KindCommand and never KindQuery; query and follow
//     are registered for KindQuery and never KindCommand. The allowlist enforces
//     that before any route sees the envelope, so a command-shaped read is refused
//     at admission rather than by a route that has to guess what was meant.
//   - This edge validates SHAPE only: the request bound, unknown fields and
//     trailing JSON. Every semantic rule — the catalogued database, the positive
//     memory id, the 100 limit, the 16-name follow scope, the same-database
//     refusal, the revision fence — is stated once by internal/palace under that
//     contract, and its typed code and cause are what reach the page. A second
//     copy here would be a second definition that can drift, and a refusal whose
//     cause is this boundary's guess instead of the stage's fact.
//
// cause_type (contracts/catalog/wire-contract.v1.md, "Refusal cause vocabulary"):
// this boundary classifies the refusals IT owns — a malformed payload is
// malformed-request, an unwired capability is capability-not-wired — and for a
// service refusal it uses replyTypedError, which prefers the producer's own
// classification and otherwise omits the field. The contract is explicit that the
// producer of the typed error owns that mapping and that the value is "copied from
// the table, never composed at the boundary", so nothing here invents a cause from
// the Palace stage's free-text underlying_cause.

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
	// SchemaPalaceCrosslinkQuery reads the rows incident to one memory in one
	// explicit database and resolves no foreign endpoint.
	SchemaPalaceCrosslinkQuery = "gormlin.palace.crosslink.query.v1"
	// SchemaPalaceCrosslinkFollow additionally resolves endpoints, inside the
	// explicitly named scope only (r52: never enumerating the catalog).
	SchemaPalaceCrosslinkFollow = "gormlin.palace.crosslink.follow.v1"
	// SchemaPalaceCrosslinkMutate is the contract's one crosslink COMMAND, so it is
	// registered for KindCommand and deliberately not for KindQuery.
	SchemaPalaceCrosslinkMutate = "gormlin.palace.crosslink.mutate.v1"
)

func init() {
	schemaTable[KindQuery][SchemaPalaceCrosslinkQuery] = struct{}{}
	schemaTable[KindReply][SchemaPalaceCrosslinkQuery] = struct{}{}
	schemaTable[KindQuery][SchemaPalaceCrosslinkFollow] = struct{}{}
	schemaTable[KindReply][SchemaPalaceCrosslinkFollow] = struct{}{}
	schemaTable[KindCommand][SchemaPalaceCrosslinkMutate] = struct{}{}
	schemaTable[KindReply][SchemaPalaceCrosslinkMutate] = struct{}{}
}

// crosslinkRequestBound is the shape bound for every crosslink payload. A follow
// scope is at most 16 names and a mutation is one tuple, so 16 KiB is generous for
// both and small enough that a blob is refused before it is parsed.
const crosslinkRequestBound = 16 << 10

// decodePalaceCrosslinkWire is strict decoding at the boundary: request bound
// first, then unknown fields, then trailing JSON. surface names the verb's own
// surface ("crosslink", "graph context", "graph expansion") so the refusal an
// operator reads says which request was rejected; the two graph verbs in
// route_palace_graph_context.go share this decoder and pass their own name.
func decodePalaceCrosslinkWire(raw []byte, target any, surface string) error {
	if len(raw) > crosslinkRequestBound {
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

// routePalaceCrosslinkRead serves query and follow. They share one route because
// they share one service and one lane; the budgets differ because follow acquires a
// ViewSet of up to 16 database snapshots and query reads none beyond the one it was
// given.
func (r *Router) routePalaceCrosslinkRead(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceCrosslink == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank crosslink reads are unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	follow := env.SchemaVersion == SchemaPalaceCrosslinkFollow
	budget := 10 * time.Second
	if follow {
		budget = 30 * time.Second
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, budget)
		defer cancel()
		var body any
		var err error
		if follow {
			var request seam.PalaceCrosslinkFollow
			if err = decodePalaceCrosslinkWire(env.Payload, &request, "crosslink follow"); err == nil {
				body, err = deps.PalaceCrosslink.FollowCrosslinks(ctx, request)
			}
		} else {
			var request seam.PalaceCrosslinkQuery
			if err = decodePalaceCrosslinkWire(env.Payload, &request, "crosslink query"); err == nil {
				body, err = deps.PalaceCrosslink.QueryCrosslinks(ctx, request)
			}
		}
		if err != nil {
			r.refusePalaceCrosslinkWire(env, err, log)
			return
		}
		logPalaceCrosslinkRead(log, env.SchemaVersion, body)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, body)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// routePalaceCrosslinkMutate serves the one command. It rides the command lane and
// carries a 2-minute budget because a link flushes the catalog file: a cancelled
// commit with no receipt is the ambiguity command_id exists to resolve, and a
// caller needs the receipt to retry against.
func (r *Router) routePalaceCrosslinkMutate(env Envelope, deps Deps, log *slog.Logger) {
	if deps.PalaceCrosslinkMutation == nil || deps.Lanes == nil {
		r.replyErrorCause(env, seam.CodeRouteUnavailable,
			"Memory Bank crosslink editing is unavailable.", seam.RefusalCapabilityNotWired, log)
		return
	}
	ok, rejection := deps.Lanes.Submit(seam.LaneCommand, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		var request seam.PalaceCrosslinkMutation
		if err := decodePalaceCrosslinkWire(env.Payload, &request, "crosslink edit"); err != nil {
			r.refusePalaceCrosslinkWire(env, err, log)
			return
		}
		receipt, err := deps.PalaceCrosslinkMutation.MutateCrosslink(ctx, request)
		if err != nil {
			r.refusePalaceCrosslinkWire(env, err, log)
			return
		}
		// The receipt's own fields, none recomputed: added/removed/already_present
		// are three distinct outcomes and the revision is what the write left behind.
		log.Info("bridge: Palace crosslink mutation completed", "schema", env.SchemaVersion,
			"command_id", receipt.CommandID, "action", receipt.Action,
			"source_db", receipt.SourceDB, "target_db", receipt.TargetDB,
			"added", receipt.Added, "removed", receipt.Removed,
			"already_present", receipt.AlreadyPresent, "replayed", receipt.Replayed,
			"crosslink_revision", receipt.CrosslinkRevision)
		kind, payload := Outbound(KindReply, env.SchemaVersion, env.CorrelationID, receipt)
		r.post(kind, payload, env.CorrelationID)
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// refusePalaceCrosslinkWire is the one refusal path for all five verbs of this
// contract (the three here and the two in route_palace_graph_context.go). A decode
// failure is this boundary's own refusal and is classified malformed-request; a
// service error keeps the producer's typed code and whatever classification the
// producer set, with ERR-PROTOCOL-UNQUALIFIED as the fallback code because an
// untyped error from a validating stage is a bad request, not a dead transport.
func (r *Router) refusePalaceCrosslinkWire(env Envelope, err error, log *slog.Logger) {
	var typed seam.TypedError
	var typedPtr *seam.TypedError
	if !errors.As(err, &typed) && !errors.As(err, &typedPtr) {
		log.Warn("bridge: Palace crosslink-contract request refused", "schema", env.SchemaVersion,
			"code", seam.CodeProtocolUnqualified, "cause_type", string(seam.RefusalMalformedRequest))
		r.replyErrorCause(env, seam.CodeProtocolUnqualified, err.Error(), seam.RefusalMalformedRequest, log)
		return
	}
	log.Warn("bridge: Palace crosslink-contract request refused", "schema", env.SchemaVersion,
		"code", string(typedCode(err, seam.CodeProtocolUnqualified)))
	r.replyTypedError(env, err, seam.CodeProtocolUnqualified, err.Error(), log)
}

// logPalaceCrosslinkRead records the counts and the provenance an operator needs to
// tell a short page from a complete one without reading source. Total is exact
// before paging, which is why it is logged beside the row count.
func logPalaceCrosslinkRead(log *slog.Logger, schema string, body any) {
	switch page := body.(type) {
	case seam.PalaceCrosslinkPage:
		log.Info("bridge: Palace crosslink query completed", "schema", schema,
			"database", page.Database, "memory_id", page.MemoryID, "rows", len(page.Rows),
			"total", page.Total, "offset", page.Offset, "limit", page.Limit,
			"crosslink_revision", page.CrosslinkRevision)
	case seam.PalaceCrosslinkFollowPage:
		log.Info("bridge: Palace crosslink follow completed", "schema", schema,
			"database", page.Database, "memory_id", page.MemoryID, "scope", page.Scope,
			"rows", len(page.Rows), "total", page.Total, "offset", page.Offset, "limit", page.Limit,
			"crosslink_revision", page.CrosslinkRevision, "generations", len(page.Generations),
			"freshness", page.Freshness)
	}
}
