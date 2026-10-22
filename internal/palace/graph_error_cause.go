package palace

// graph_error_cause.go — ruling 65: "CauseType is filled by the producing
// stage, from the table." This file is the producing stage's one mapping from
// its own typed refusal vocabulary (the `cause` string every graphError call
// site already passes, and which the diagnostics already log) into the closed
// `cause_type` vocabulary of contracts/catalog/wire-contract.v1.md "Refusal
// cause vocabulary".
//
// W-native; no quarry provenance. The quarry produced no typed error and no
// cause classification at all, so there is nothing to lift: its graph reads
// returned bare `error` values.
//
// Named split of internal/palace/graph_query.go at the graphError boundary, for
// CLAUDE.md's 300-line bound. graph_query.go's graphError is the ONE producer
// this table serves, which is why the crosslink stages (crosslink_query.go's
// crosslinkRefused, crosslink_follow.go through it) and the graph-context stage
// (graph_context_wire.go's graphExpandRefused) are covered by editing nothing:
// both call graphError, so both get the classification from here.
//
// Why this and not the boundary: wire-contract.v1.md says "the producer of the
// typed error owns the mapping, and the value is copied from the table, never
// composed at the boundary", and internal/bridge/route_palace_crosslink.go:36-40
// says the same from the consuming side. internal/bridge's own code table has
// no row for ERR-ROUTE-UNAVAILABLE or ERR-PROTOCOL-UNQUALIFIED — the two codes
// these stages produce most — precisely because one code covers many refusals
// there (internal/bridge/refusal_cause_map.go:12-17). That is the gap ruling 65
// closes: the stage knows which refusal happened, so the stage says so.
//
// Two layers, in order, and no third:
//
//  1. graphRefusalByCause — the exact stage cause. One row per cause string any
//     graphError/crosslinkRefused/graphExpandRefused call site passes, and the
//     row is copied from the contract table.
//  2. graphRefusalByCode — the (code, phase) fallback for a cause this table
//     does not name, which today is only graph_mutation.go:39, where the cause
//     is a validation error's own text rather than a fixed token. Every code
//     and phase these stages produce has a row, so every refusal a graphError
//     produces reaches the route classified.
//
// A value this file cannot establish stays RefusalUnclassified and the field is
// omitted, which the contract states is the correct smaller claim ("A producer
// that cannot classify its refusal omits the field"). Nothing here guesses.

import "github.com/jeffpierce/gormlin/internal/seam"

// graphRefusalByCause maps this stage's own cause tokens onto the closed wire
// vocabulary. Grouped by the contract row each group is copied from, so a new
// call site's cause has one obvious place to land.
var graphRefusalByCause = map[string]seam.RefusalCause{
	// capability-not-wired: "The route exists but its host capability is not
	// installed in this composition." A nil Store IS the uninstalled capability.
	"store_unavailable": seam.RefusalCapabilityNotWired,

	// target-not-found: "The named binding, route, source, or record does not
	// resolve." A database absent from the catalog, a memory id with no row, a
	// removal naming an edge that is not there, a crosslink row id that does not
	// resolve, and a seed the type seam cannot lift are all this refusal — the
	// request was well formed and named something that is not there.
	"snapshot_unavailable":  seam.RefusalTargetNotFound,
	"memory_missing":        seam.RefusalTargetNotFound,
	"graph_edge_missing":    seam.RefusalTargetNotFound,
	"crosslink_row_missing": seam.RefusalTargetNotFound,
	"seed_unliftable":       seam.RefusalTargetNotFound,

	// malformed-request: "An envelope, payload, or control body is not the shape
	// its schema requires." Every one of these is a field whose VALUE is not a
	// shape the schema admits — an unknown direction, a non-positive id, a
	// duplicate seed, an unregistered mode.
	"invalid_query":               seam.RefusalMalformedRequest,
	"invalid_direction":           seam.RefusalMalformedRequest,
	"crosslink_query_invalid":     seam.RefusalMalformedRequest,
	"crosslink_page_invalid":      seam.RefusalMalformedRequest,
	"crosslink_scope_invalid":     seam.RefusalMalformedRequest,
	"crosslink_scope_duplicate":   seam.RefusalMalformedRequest,
	"graph_database_invalid":      seam.RefusalMalformedRequest,
	"graph_seed_invalid":          seam.RefusalMalformedRequest,
	"graph_seed_duplicate":        seam.RefusalMalformedRequest,
	"graph_context_depth_invalid": seam.RefusalMalformedRequest,
	"graph_context_mode_invalid":  seam.RefusalMalformedRequest,
	"walk_bound_invalid":          seam.RefusalMalformedRequest,
	"graph_expand_cap_negative":   seam.RefusalMalformedRequest,

	// missing-coordinates: "A required identity, target, or generation
	// coordinate was absent or empty." These are absence, not a bad value: an
	// empty scope, a scope that omits the database being queried, no seeds at
	// all, and an absent cap (which graph_context_wire.go refuses rather than
	// defaulting, because a zero cap is a valid instruction).
	"crosslink_scope_empty":            seam.RefusalMissingCoordinates,
	"crosslink_scope_missing_database": seam.RefusalMissingCoordinates,
	"graph_seeds_empty":                seam.RefusalMissingCoordinates,
	"graph_expand_cap_required":        seam.RefusalMissingCoordinates,

	// request-too-large: "A message or reply exceeded its declared byte bound."
	// Read as the declared bound generally, which is the only row in the closed
	// table that classifies "the caller asked for more than the declared bound
	// allows"; the alternative would be to omit the field on a refusal the stage
	// understands exactly. The stage's own cause token stays in
	// underlying_cause.type, so which bound was hit is never lost.
	"query_limit_bound":              seam.RefusalRequestTooLarge,
	"crosslink_limit_bound":          seam.RefusalRequestTooLarge,
	"crosslink_scope_bound_exceeded": seam.RefusalRequestTooLarge,
	"graph_seeds_bound_exceeded":     seam.RefusalRequestTooLarge,
	"crosslink_bound_exceeded":       seam.RefusalRequestTooLarge,

	// generation-stale: "The caller's generation or revision is behind the
	// host's." Exactly the revision fence on both mutation surfaces.
	"graph_revision_mismatch":     seam.RefusalGenerationStale,
	"crosslink_revision_mismatch": seam.RefusalGenerationStale,

	// revision-conflict: "A compare-and-set or commit lost a race to another
	// writer." A replayed command id whose payload differs is that conflict.
	"command_payload_conflict": seam.RefusalRevisionConflict,

	// internal-error: "Classified refusal of last resort: the producer has no
	// narrower value." A malformed stored snapshot, an exhausted revision
	// counter and a failed persist are all host-side faults with no narrower
	// row; none of them is a request the caller can reshape.
	"snapshot_malformed":          seam.RefusalInternalError,
	"graph_revision_overflow":     seam.RefusalInternalError,
	"crosslink_revision_overflow": seam.RefusalInternalError,
	"snapshot_save_failed":        seam.RefusalInternalError,
	"catalog_save_failed":         seam.RefusalInternalError,
}

// graphRefusalCodePhase keys the fallback layer. Both halves matter: the same
// code means a different refusal in a different phase here (ERR-ROUTE-UNAVAILABLE
// at routing is an unreachable dependency; at reconciliation it is corrupt
// stored state), which is exactly why internal/bridge cannot classify these
// codes on its own.
type graphRefusalCodePhase struct {
	code  seam.Code
	phase seam.Phase
}

// graphRefusalByCode covers every (code, phase) pair these stages construct, so
// a cause token the exact table does not name still reaches the route
// classified rather than bare.
var graphRefusalByCode = map[graphRefusalCodePhase]seam.RefusalCause{
	{seam.CodeProtocolUnqualified, seam.PhaseValidation}:  seam.RefusalMalformedRequest,
	{seam.CodeRouteUnavailable, seam.PhaseRouting}:        seam.RefusalDependencyUnavailable,
	{seam.CodeRouteUnavailable, seam.PhaseReconciliation}: seam.RefusalInternalError,
	{seam.CodeGenerationStale, seam.PhaseValidation}:      seam.RefusalGenerationStale,
	{seam.CodeCommitConflict, seam.PhaseReconciliation}:   seam.RefusalRevisionConflict,
	{seam.CodeCommitConflict, seam.PhaseCommit}:           seam.RefusalRevisionConflict,
}

// graphRefusalCause is the whole of ruling 65's mapping: the exact cause first,
// the (code, phase) pair second, unclassified third. Wire() is applied by both
// layers so an unregistered value can never leave this package — seam owns the
// closed set and drops anything outside it.
func graphRefusalCause(code seam.Code, phase seam.Phase, cause string) seam.RefusalCause {
	if mapped, ok := graphRefusalByCause[cause]; ok {
		return mapped.Wire()
	}
	return graphRefusalByCode[graphRefusalCodePhase{code: code, phase: phase}].Wire()
}
