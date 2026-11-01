// ported from gormlin-app internal/palace/edge_class_backfill.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// The ONE shared legacy edge-class classifier (ruling 44), used by the crosslink
// owner's legacy import (ruling 13) and by citations. Do not add a second
// classifier anywhere.
//
// seam adaptation: the decision itself is the quarry's legacyRowClass, which lives
// in internal/palace/graph_storage_join.go — a file the port manifest lists as
// reference only — so the DECISION ports here, where ruling 44 puts it, together
// with the LegacyGraphRow / AmbiguousLegacyRow vocabulary it reports through. The
// quarry's own edge_class_backfill.go wrappers port around it: classifyStoredEdge
// becomes ClassifyStoredEdgeClass and backfillEdgeClasses/backfillCrossDBEdgeClasses
// become one View-based walk, because W never stamps a class onto a stored row on
// load. Ruling 13 is explicit: a class-3 (and every other unclassified) quarry
// .bin/.gob row is classified ON READ into the W EdgeClass table with NO migration
// file, so there is nothing to back-fill and nothing to persist; W's numbers match
// the quarry's table exactly (types.go), which is what makes classify-on-read
// sound. Engine.EdgeClassQuarantine's read lock over e.outEdges becomes
// View.EachEdge, which already yields each logical row once in deterministic
// order, so the quarry's "walk the outbound view only, to avoid an artificial
// duplicate for the inbound index" note is satisfied by the seam itself.
//
// AMBIGUOUS ROWS ARE LEFT UNCLASSIFIED ON PURPOSE. The classifier refuses rather
// than guesses: an unregistered relation, a gated relation, a creator/relation
// conflict. Guessing a class for one of those would manufacture authority out of
// nothing, which is the precise failure the whole class taxonomy exists to
// prevent. They are counted and reported with their evidence and their reason
// (ruling 13, ruling 36), and the citation drift report reads `not-observed` until
// it consumes this report.
//
// THE ORDER IS LOAD-BEARING. CreatedBy first, the relation registry second,
// deliberately in that order, because the autolinker's "relates_to" is ALSO a
// registered authored relation and registry-first would relabel thousands of
// machine-derived rows as authored claims.
//
// divergences:
//   - R22 the quarry's ClassifyLegacyRow refuses a row whose Strength is outside
//     [0,1] with reason strength_out_of_range. That gate is in the TYPED LIFT, not
//     in legacyRowClass, and it is not ported at all: ruling 22 lifts a stored
//     strength above 1 to confidence 1 and preserves the stored value, because
//     refusing would make old data unreadable. The lift and its clamp are
//     graph_typed_edge_lift.go's (the crosslink owner's); this file decides a CLASS
//     only and never reads Strength, so LegacyAmbiguousStrengthOutOfRange and
//     LegacyAmbiguousMissingTimestamp port as reason constants the lift's callers
//     can still report, with no producer here.
//   - the quarry's legacyRowEvidence(row) is named legacyGraphRowEvidence here:
//     graph_typed_edge_lift.go already declares legacyRowEvidence(database, Edge)
//     for the same purpose over a stored Edge, and two functions cannot share one
//     name. Both render the same storage coordinates.
//
// Test not carried: edge_class_quarantine_test.go builds a quarry *Engine by hand
// (NewNamed, then assigning e.outEdges/e.inEdges directly) and calls Load — not
// carried, covered by edge_class_classify_test.go, which asserts the same
// refusal-preserved, graph-row-preserved and reason-grouped rules at value level
// over a View. edge_class_write_contract_test.go asserts through *Engine, DBManager
// and MetaDB write paths that do not port — not carried, covered by
// graph_mutation.go's own class assertions in the Store owner's tests. Neither is
// deleted from the quarry.
package palace

import (
	"fmt"
	"time"
)

// Creator tags that mark a row as machine-derived rather than authored. These are
// matched exactly; a row whose creator is not one of these and not empty is still
// eligible to be an authored claim.
const (
	// legacyCreatorAutoLink is what the quarry's autolinker stamps
	// (engine_autolink.go, AutoLink: CreatedBy: "auto").
	legacyCreatorAutoLink = "auto"

	// legacyCreatorAutoLinkPreRename is the SAME mechanism under its older tag. It
	// is not in any current code path — it is in the data: 72 live rows carry it,
	// all relates_to, all with a fractional strength, the newest from 2026-02-23,
	// i.e. an autolinker that stopped writing before the current one started.
	// Treating it as similarity is a reading of observed rows, not an assumption
	// about a writer.
	legacyCreatorAutoLinkPreRename = "auto_link"

	// legacyCreatorExplicitRef is what the quarry's reference linker stamps on a
	// citation edge (dbmanager_refs.go, LinkExplicitRefs: CreatedBy: "auto-ref").
	legacyCreatorExplicitRef = "auto-ref"
)

// LegacyGraphRow is one persisted graph row, flattened so a same-database Edge and
// a cross-database row classify through one path. It is a faithful copy of the
// stored row: no defaulting, no normalization. It is what an AmbiguousLegacyRow
// hands back, so a row that could not be classified is still fully inspectable.
type LegacyGraphRow struct {
	// SourceDB and TargetDB are the logical database names. For a same-database
	// row both are the View's database; the snapshot itself does not record them,
	// so the caller supplies them.
	SourceDB string
	TargetDB string

	SourceID      int64
	TargetID      int64
	RelationType  string
	Strength      float64
	CreatedAt     time.Time
	CreatedBy     string
	Bidirectional bool
	Metadata      map[string]interface{}
}

// AmbiguousLegacyRow is a row that did not classify cleanly. It carries the raw
// row and a machine-readable reason. A row lands here instead of being guessed
// into a class: the count of these is the measurement of how much unlabeled sludge
// the graph carries, and a guess would destroy exactly that measurement.
type AmbiguousLegacyRow struct {
	Row    LegacyGraphRow
	Reason string // one of the LegacyAmbiguous* codes
	Detail string // human-readable specifics
}

// Ambiguity reason codes. These are stable identifiers for reporting.
const (
	// LegacyAmbiguousUnregisteredRelation: the relation type is not in the frozen
	// relation table at all.
	LegacyAmbiguousUnregisteredRelation = "unregistered_relation"

	// LegacyAmbiguousGatedRelation: the relation type is registered but
	// RelationStatusInactive. Registered-but-gated is precisely the case where a
	// class must not be invented — the type exists, its write policy says not yet.
	LegacyAmbiguousGatedRelation = "gated_relation"

	// LegacyAmbiguousCreatorRelationConflict: a derived-creator tag on a relation
	// that mechanism does not produce (e.g. CreatedBy "auto" on something other
	// than relates_to). Either the row or this file's model of the writers is
	// wrong; both cases require a human.
	LegacyAmbiguousCreatorRelationConflict = "creator_relation_conflict"

	// LegacyAmbiguousStrengthOutOfRange and LegacyAmbiguousMissingTimestamp are the
	// TYPED LIFT's refusals, not this classifier's: see this file's R22 divergence.
	// They port as vocabulary so a lift caller reports the same codes.
	LegacyAmbiguousStrengthOutOfRange = "strength_out_of_range"
	LegacyAmbiguousMissingTimestamp   = "missing_timestamp"

	// LegacyAmbiguousInvalidEndpoint: a database name or id could not form a valid
	// NodeRef (empty, or containing the reserved separator).
	LegacyAmbiguousInvalidEndpoint = "invalid_endpoint"

	// LegacyAmbiguousValidationFailed: the assembled typed edge failed
	// SemanticEdge.Validate for a reason the checks above did not catch.
	LegacyAmbiguousValidationFailed = "validation_failed"
)

// LegacyRowFromEdge flattens one same-database stored edge. Both endpoints use
// database because a snapshot's adjacency is same-database by construction.
func LegacyRowFromEdge(database string, edge Edge) LegacyGraphRow {
	return LegacyGraphRow{
		SourceDB: database, TargetDB: database,
		SourceID: edge.SourceID, TargetID: edge.TargetID,
		RelationType: edge.RelationType, Strength: edge.Strength,
		CreatedAt: edge.CreatedAt, CreatedBy: edge.CreatedBy,
		Bidirectional: edge.Bidirectional, Metadata: edge.Metadata,
	}
}

// ClassifyStoredEdgeClass decides the class of one same-database persisted edge. A
// nil ambiguity means the row has a class; a non-nil ambiguity is preserved for
// the operator quarantine rather than reduced to a count.
func ClassifyStoredEdgeClass(database string, edge Edge) (EdgeClass, *AmbiguousLegacyRow) {
	return ClassifyLegacyRowClass(LegacyRowFromEdge(database, edge))
}

// ClassifyLegacyRowClass is the one classifier every legacy-row reader calls. Its
// order is CreatedBy first, then the frozen relation table — see this file's
// header for why that order cannot be swapped.
func ClassifyLegacyRowClass(row LegacyGraphRow) (EdgeClass, *AmbiguousLegacyRow) {
	class, _, ambiguity := legacyRowClass(row)
	if ambiguity != nil {
		return EdgeClassUnclassified, ambiguity
	}
	return class, nil
}

// ClassifyLegacyRowActor is the classifier plus the Provenance.Actor a typed lift
// should stamp, for the one caller that needs both without classifying twice.
func ClassifyLegacyRowActor(row LegacyGraphRow) (EdgeClass, string, *AmbiguousLegacyRow) {
	return legacyRowClass(row)
}

// legacyRowClass decides the storage class and the provenance actor, or reports
// why the row is ambiguous.
func legacyRowClass(row LegacyGraphRow) (EdgeClass, string, *AmbiguousLegacyRow) {
	switch row.CreatedBy {
	case legacyCreatorExplicitRef:
		// The citation mechanism only ever stamps this on a RelationReferences
		// edge. Anything else with this creator is a shape neither writer produces.
		if row.RelationType != RelationReferences {
			return EdgeClassUnclassified, "", legacyAmbiguity(row, LegacyAmbiguousCreatorRelationConflict,
				fmt.Sprintf("creator %q is the citation mechanism but relation is %q, not %q",
					row.CreatedBy, row.RelationType, RelationReferences))
		}
		return EdgeClassCitation, row.CreatedBy, nil

	case legacyCreatorAutoLink, legacyCreatorAutoLinkPreRename:
		if row.RelationType != RelationRelatesTo {
			return EdgeClassUnclassified, "", legacyAmbiguity(row, LegacyAmbiguousCreatorRelationConflict,
				fmt.Sprintf("creator %q is the similarity mechanism but relation is %q, not %q",
					row.CreatedBy, row.RelationType, RelationRelatesTo))
		}
		return EdgeClassSimilarity, row.CreatedBy, nil
	}

	// A RelationReferences row that did NOT come from the citation mechanism is not
	// a citation this classifier can vouch for, and it is not an authored claim
	// either — "references" is not an active registered relation. It falls through
	// to the registry lookup below and lands as unregistered_relation or
	// gated_relation, which is the honest answer.

	definition, err := LookupRelationType(row.RelationType)
	if err != nil {
		return EdgeClassUnclassified, "", legacyAmbiguity(row, LegacyAmbiguousUnregisteredRelation,
			fmt.Sprintf("relation %q is not in the relation registry", row.RelationType))
	}
	if definition.Status != RelationStatusActive {
		return EdgeClassUnclassified, "", legacyAmbiguity(row, LegacyAmbiguousGatedRelation,
			fmt.Sprintf("relation %q is registered but %s", row.RelationType, definition.Status))
	}

	actor := row.CreatedBy
	if actor == "" {
		actor = liftNoCreatorActor
	}
	return EdgeClassSemantic, actor, nil
}

// legacyGraphRowEvidence renders a row back to its storage coordinates, so a
// refusal can always be traced to the exact row that caused it. See the header's
// naming divergence.
func legacyGraphRowEvidence(row LegacyGraphRow) string {
	return fmt.Sprintf("legacy-row:%s:%d->%s:%d[%s]",
		row.SourceDB, row.SourceID, row.TargetDB, row.TargetID, row.RelationType)
}

func legacyAmbiguity(row LegacyGraphRow, reason, detail string) *AmbiguousLegacyRow {
	return &AmbiguousLegacyRow{Row: detachedLegacyGraphRow(row), Reason: reason, Detail: detail}
}

// detachedLegacyGraphRow prevents a caller from mutating the snapshot's borrowed
// Edge.Metadata through a report it was handed. Edge.Metadata is borrowed under
// the seam's read-only rule, so a report that keeps it must copy it.
func detachedLegacyGraphRow(row LegacyGraphRow) LegacyGraphRow {
	if row.Metadata == nil {
		return row
	}
	metadata := make(map[string]interface{}, len(row.Metadata))
	for key, value := range row.Metadata {
		metadata[key] = value
	}
	row.Metadata = metadata
	return row
}
