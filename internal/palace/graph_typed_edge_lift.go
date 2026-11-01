// W-native; no quarry provenance. Reference only: internal/palace/graph_storage_join.go
// (LegacyRowsFromEngine, ClassifyLegacyRow) is the quarry's closest analogue
// — a read-only join from persisted rows to the typed layer — but that file
// is import-legacy machinery for the Store owner's crosslink write path
// (requested, not built here). This file is the one-directional identity
// bridge the port manifest's crosslink section names between a stored Edge
// (types.go, Store owner) and ClassedSemanticEdge (graph_semantic_edge.go,
// this leaf), implementing this contract's "Type seam" section verbatim.
package palace

import (
	"fmt"
	"math"
	"strconv"
)

// legacyNodeKind is the NodeRef.Kind every lifted endpoint gets: both W and
// the quarry address memories and nothing else, so the kind is a constant
// rather than something inferred per row.
const legacyNodeKind = "memory"

// liftNoCreatorActor is the Provenance.Actor used when a stored row records no
// creator at all: the lift itself is the only actor observed, not a guess at who wrote the row.
const liftNoCreatorActor = "legacy_lift"

// LiftedEdge pairs the typed claim with the exact stored strength the type
// seam clamped away, so a caller that must preserve it on a hop or in a
// receipt (ruling 22) never has to re-read storage to recover it.
type LiftedEdge struct {
	ClassedSemanticEdge
	// StoredStrength is the exact value Edge.Strength carried before any
	// ruling-22 clamp. Equal to Confidence when no clamp applied.
	StoredStrength float64
	// Clamped reports whether StoredStrength exceeded 1 and Confidence was
	// therefore lifted to 1 rather than reflecting the stored value.
	Clamped bool
}

// LiftStoredEdge maps one stored Edge, addressed by database, into the typed
// graph vocabulary — the sole identity bridge between a memory ID and a
// NodeRef (ruling 41's NodeRef, imported, never redeclared here). It is
// pure: the lifted value is never written back, never persisted and adds no
// snapshot field.
//
// A zero CreatedAt refuses rather than substituting now, so a claim's
// valid-from is never invented. A non-finite strength refuses, as graph
// query already refuses it; a strength outside [0,1] but otherwise finite
// does not refuse — it lifts as confidence 1 with the exact stored value
// preserved on the returned LiftedEdge (ruling 22), because refusing an
// out-of-range legacy strength would make old data unreadable.
func LiftStoredEdge(database string, edge Edge) (LiftedEdge, error) {
	from, err := NewNodeRef(database, legacyNodeKind, strconv.FormatInt(edge.SourceID, 10))
	if err != nil {
		return LiftedEdge{}, fmt.Errorf("palace: lift source endpoint: %w", err)
	}
	to, err := NewNodeRef(database, legacyNodeKind, strconv.FormatInt(edge.TargetID, 10))
	if err != nil {
		return LiftedEdge{}, fmt.Errorf("palace: lift target endpoint: %w", err)
	}
	if edge.CreatedAt.IsZero() {
		return LiftedEdge{}, fmt.Errorf("palace: lift %s: row has no created-at timestamp to use as valid-from", legacyRowEvidence(database, edge))
	}
	if math.IsNaN(edge.Strength) || math.IsInf(edge.Strength, 0) {
		return LiftedEdge{}, fmt.Errorf("palace: lift %s: strength %v is not finite", legacyRowEvidence(database, edge), edge.Strength)
	}

	confidence, clamped := liftConfidenceFromStrength(edge.Strength)
	if confidence < 0 {
		// A negative stored strength is not covered by ruling 22 (which
		// only lifts values ABOVE the range): it is not a confidence at
		// all, and inventing zero would misreport a negative claim as
		// neutral rather than surfacing the bad row.
		return LiftedEdge{}, fmt.Errorf("palace: lift %s: strength %v is negative", legacyRowEvidence(database, edge), edge.Strength)
	}

	actor := edge.CreatedBy
	source := ProvenanceSourceMigration
	if liftIsNativeCommandPath(edge.CreatedBy) {
		source = ProvenanceSourceOperator
	}
	if actor == "" {
		actor = liftNoCreatorActor
	}

	semantic := SemanticEdge{
		From:         from,
		To:           to,
		RelationType: edge.RelationType,
		Provenance: Provenance{
			Source:    source,
			Actor:     actor,
			CreatedAt: edge.CreatedAt,
		},
		Confidence: confidence,
		ValidFrom:  edge.CreatedAt,
		Retracted:  false,
	}

	return LiftedEdge{
		ClassedSemanticEdge: ClassedSemanticEdge{SemanticEdge: semantic, Class: edge.Class},
		StoredStrength:      edge.Strength,
		Clamped:             clamped,
	}, nil
}

// liftConfidenceFromStrength is ruling 22's one clamp, declared once for every
// surface that has to state a confidence for a stored strength: a value above 1
// reads as confidence 1 and reports that it was clamped, so the caller carries
// the exact stored number on the hop or in its receipt. Nothing else is
// adjusted — the caller has already refused a non-finite strength, and a
// negative strength is not covered by the ruling and refuses at the caller.
func liftConfidenceFromStrength(strength float64) (confidence float64, clamped bool) {
	if strength > 1 {
		return 1, true
	}
	return strength, false
}

// liftIsNativeCommandPath reports whether createdBy names a W-native command
// path rather than a legacy or migrated tag. Every native mutation command
// this Store owns stamps CreatedBy with its own "palace.<family>.<verb>"
// path (graph_mutation.go stamps "palace.graph.mutate"; a future
// palace.crosslink.mutate does the same), so the "palace." prefix is the one
// vocabulary this file needs — never an agent identity, since no
// caller-supplied author is accepted at this boundary.
func liftIsNativeCommandPath(createdBy string) bool {
	const prefix = "palace."
	if len(createdBy) <= len(prefix) {
		return false
	}
	return createdBy[:len(prefix)] == prefix
}

// legacyRowEvidence renders a stored row back to its storage coordinates, so
// a refusal can always be traced to the exact row that caused it.
func legacyRowEvidence(database string, edge Edge) string {
	return fmt.Sprintf("%s:%d->%s:%d[%s]", database, edge.SourceID, database, edge.TargetID, edge.RelationType)
}
