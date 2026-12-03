package palace

// projection_error_cause.go — CauseType via one table per producer family.
// projectionError gets a cause table in the graph_error_cause.go pattern
// covering index-coverage, citations, crosslink-follow, authority, similarity
// rebuild, projection_view/source, maintenance gates; recall's own refusal
// sites and backup_errors.go likewise.
//
// Gormlin-native; nothing ported. The earlier implementation produced no typed error and no cause
// classification at all on any of these paths.
//
// Named split of internal/palace/projection_diagnostics.go at the projectionError
// boundary, for the 300-line file limit, and the exact shape
// graph_error_cause.go takes for graphError. That symmetry is the point: there is
// one table per PRODUCER FAMILY, and this package has three producers —
// graphError (graph/crosslink/graph-context), projectionError (everything routed
// through the projection seam) and backupError (backup_error_cause.go).
//
// WHY ONE TABLE COVERS EIGHT CONTRACTS. Every stage covered here constructs its
// refusals through projectionError, projectionUnavailable or projectionRefused —
// index_coverage.go, citation_service.go, citation_projection.go,
// crosslink_follow_projection.go, crosslink_query.go, crosslink_store.go,
// authority_projection.go, authority_centering.go, similarity_service.go,
// similarity_projection_rebuild.go, projection_source.go, projection_view.go,
// projection_vectors.go, maintenance_audit.go, maintenance_repair.go,
// maintenance_repair_gates.go, bootstrap.go, recall.go, recall_options.go,
// whiff_embedder.go, edge_class_quarantine.go. Filling CauseType inside
// projectionError therefore classifies all of them at once, and a new call site
// gets classified by adding one row here rather than by touching a boundary.
//
// Why here and not at the boundary: the producer of the typed error owns the
// mapping, and the value is copied from the table, never composed at the
// boundary. internal/bridge's own code table cannot do this work
// — ERR-ROUTE-UNAVAILABLE covers most of these refusals and means a different
// thing in each (bridge/refusal_cause_map.go:12-17 says so) — and a tool family
// sees only the typed error it is handed.
//
// Two layers, in order, and no third, exactly as graph_error_cause.go:
//
//  1. projectionRefusalByCause — the exact stage cause. One row per cause token
//     any call site above passes, copied from the contract table.
//  2. projectionRefusalByCode — the (code, phase) fallback, for the call sites
//     whose cause is a validation error's own TEXT rather than a fixed token
//     (bootstrap.go:130/143/153 and maintenance_audit_findings.go pass err.Error()
//     or a message). Every code and phase these stages produce has a row.
//
// A value this file cannot establish stays RefusalUnclassified and the field is
// omitted, which the contract states is the correct smaller claim. Nothing here
// guesses.

import "github.com/jeffpierce/gormlin/internal/seam"

// projectionRefusalByCause maps this family's cause tokens onto the closed wire
// vocabulary. Grouped by the contract row each group is copied from.
var projectionRefusalByCause = map[string]seam.RefusalCause{
	// capability-not-wired: "The route exists but its host capability is not
	// installed in this composition." A nil Store or a nil ProjectionSource IS the
	// uninstalled capability: the route exists and this composition has no Palace
	// behind it. Distinct from dependency-unavailable below, which is a database
	// that exists and would not load.
	"store_unavailable": seam.RefusalCapabilityNotWired,

	// dependency-unavailable: "A required host dependency could not be reached."
	// projection_unavailable is the seam's own word for an absent, unreadable or
	// catalog-mismatched database, a projection whose source failed to load, and a
	// rebuild that failed — every one of them a dependency this stage needed and
	// could not read. It is deliberately NOT target-not-found: the seam forbids
	// concluding "no citations" or "no neighbors" from a snapshot that failed to
	// load, so the refusal must not read as "the thing is not there".
	CauseProjectionUnavailable:       seam.RefusalDependencyUnavailable,
	"bootstrap_profiles_unavailable": seam.RefusalDependencyUnavailable,
	// A similarity build that failed with an untyped error (similarityErrorCause):
	// the same failed rebuild projection_unavailable names, under the token its
	// retained failure and every later read report.
	"similarity_unavailable": seam.RefusalDependencyUnavailable,

	// generation-stale: "The caller's generation or revision is behind the host's."
	// Exactly the two seam states that mean the derived answer describes bytes that
	// are no longer current.
	CauseProjectionStale:      seam.RefusalGenerationStale,
	CauseProjectionRebuilding: seam.RefusalGenerationStale,

	// internal-error: "Classified refusal of last resort: the producer has no
	// narrower value." Reading a released View is a defect in the CALLER inside this
	// package, not a request the caller outside it can reshape, and a failed persist
	// is a host-side fault.
	CauseProjectionViewReleased: seam.RefusalInternalError,
	"snapshot_save_failed":      seam.RefusalInternalError,

	// request-too-large: "A message or reply exceeded its declared byte bound."
	// Read as the declared bound generally, the same reading graph_error_cause.go
	// takes: it is the only row in the closed table that classifies "more than the
	// declared bound allows". The stage's own token stays in
	// underlying_cause.type, so WHICH bound was hit is never lost.
	CauseProjectionBoundExceeded:    seam.RefusalRequestTooLarge,
	"citation_scope_bound_exceeded": seam.RefusalRequestTooLarge,
	"recall_databases_too_many":     seam.RefusalRequestTooLarge,
	"recall_query_too_long":         seam.RefusalRequestTooLarge,
	"ids_out_of_range":              seam.RefusalRequestTooLarge,
	"page_out_of_range":             seam.RefusalRequestTooLarge,

	// missing-coordinates: "A required identity, target, or generation coordinate
	// was absent or empty." Absence, not a bad value: no database named, no
	// database in the scope, no command id, and no routing at all.
	"database_unqualified":       seam.RefusalMissingCoordinates,
	"command_id_invalid":         seam.RefusalMissingCoordinates,
	"citation_scope_empty":       seam.RefusalMissingCoordinates,
	"projection_viewset_empty":   seam.RefusalMissingCoordinates,
	"recall_databases_empty":     seam.RefusalMissingCoordinates,
	"bootstrap_routing_required": seam.RefusalMissingCoordinates,

	// unknown-action: "The named action is not one this surface implements."
	// Both surfaces that dispatch on an action string.
	"citation_action_unknown": seam.RefusalUnknownAction,
	"action_unknown":          seam.RefusalUnknownAction,

	// target-not-found: "The named binding, route, source, or record does not
	// resolve." A profile name the install does not have is well formed and names
	// something that is not there; the refusal even lists what IS configured.
	"bootstrap_unknown_profile": seam.RefusalTargetNotFound,

	// malformed-request: "An envelope, payload, or control body is not the shape
	// its schema requires." Every one of these is a field whose VALUE is not a
	// shape the schema admits — an invalid database name, a duplicated name, a
	// non-positive id, an out-of-range limit, a non-finite score, a filter word
	// outside its closed set, an incomplete cohort, a scope the parser rejects.
	"projection_database_invalid":  seam.RefusalMalformedRequest,
	"projection_viewset_duplicate": seam.RefusalMalformedRequest,
	"projection_memory_id_invalid": seam.RefusalMalformedRequest,
	"projection_min_score_invalid": seam.RefusalMalformedRequest,
	"projection_cohort_invalid":    seam.RefusalMalformedRequest,
	"invalid_request":              seam.RefusalMalformedRequest,
	"citation_cursor_invalid":      seam.RefusalMalformedRequest,
	"citation_cursor_stale":        seam.RefusalGenerationStale,
	"citation_limit_invalid":       seam.RefusalMalformedRequest,
	"citation_query_invalid":       seam.RefusalMalformedRequest,
	"citation_scope_invalid":       seam.RefusalMalformedRequest,
	"citation_scope_duplicate":     seam.RefusalMalformedRequest,
	"recall_database_invalid":      seam.RefusalMalformedRequest,
	"recall_database_duplicate":    seam.RefusalMalformedRequest,
	"recall_query_empty":           seam.RefusalMalformedRequest,
	"recall_query_not_utf8":        seam.RefusalMalformedRequest,
	"recall_archive_invalid":       seam.RefusalMalformedRequest,
	"recall_graph_top_n_invalid":   seam.RefusalMalformedRequest,
	"bootstrap_scope_invalid":      seam.RefusalMalformedRequest,
}

// projectionRefusalCodePhase keys the fallback layer. Both halves matter for the
// same reason they do in graph_error_cause.go: ERR-ROUTE-UNAVAILABLE at routing is
// an unreachable dependency, and at validation it is a bound this stage refused to
// publish past.
type projectionRefusalCodePhase struct {
	code  seam.Code
	phase seam.Phase
}

// projectionRefusalByCode covers every (code, phase) pair these stages construct.
// projectionUnavailable is always (ERR-ROUTE-UNAVAILABLE, routing) and
// projectionRefused is always (ERR-PROTOCOL-UNQUALIFIED, validation), so the two
// rows for those are the whole of the common path; the remaining four are the
// explicit projectionError call sites.
var projectionRefusalByCode = map[projectionRefusalCodePhase]seam.RefusalCause{
	{seam.CodeProtocolUnqualified, seam.PhaseValidation}:  seam.RefusalMalformedRequest,
	{seam.CodeRouteUnavailable, seam.PhaseRouting}:        seam.RefusalDependencyUnavailable,
	{seam.CodeCitationSizeLimit, seam.PhaseValidation}:    seam.RefusalRequestTooLarge,
	{seam.CodeRouteUnavailable, seam.PhaseValidation}:     seam.RefusalRequestTooLarge,
	{seam.CodeRouteUnavailable, seam.PhaseReconciliation}: seam.RefusalInternalError,
	{seam.CodeGenerationStale, seam.PhaseValidation}:      seam.RefusalGenerationStale,
	{seam.CodeCommitConflict, seam.PhaseReconciliation}:   seam.RefusalRevisionConflict,
	{seam.CodeCommitConflict, seam.PhaseCommit}:           seam.RefusalRevisionConflict,
}

// projectionRefusalCause is the whole of the mapping for this family: the
// exact cause first, the (code, phase) pair second, unclassified third. Wire() is
// applied by both layers so an unregistered value can never leave this package.
func projectionRefusalCause(code seam.Code, phase seam.Phase, cause string) seam.RefusalCause {
	if mapped, ok := projectionRefusalByCause[cause]; ok {
		return mapped.Wire()
	}
	return projectionRefusalByCode[projectionRefusalCodePhase{code: code, phase: phase}].Wire()
}
