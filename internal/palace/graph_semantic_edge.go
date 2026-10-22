// ported from gormlin-app internal/palace/graph_semantic_edge.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim. NodeRef is imported from
// graph_node_ref.go (palace-authority-maintenance.v1.md, ruling 41) rather
// than redeclared. This file's Validate stays the quarry's strict
// Confidence-in-[0,1] constructor gate for a SemanticEdge built directly
// from a request (the crosslink mutation write path, requested from the
// Store owner — see this leaf's reported requests); it is deliberately not
// the ruling-22 lift-to-1 path, which reads a stored Edge whose legacy
// strength may already exceed 1 and must never refuse for that reason alone
// (graph_typed_edge_lift.go).
// divergences: none.
package palace

import (
	"fmt"
	"math"
	"strings"
	"time"
	"unicode"
)

// ProvenanceSource identifies how an authored claim entered the system.
// This is an alias rather than a second runtime representation so callers can
// still provide ordinary strings while construction validates the vocabulary.
type ProvenanceSource = string

const (
	ProvenanceSourceOperator  ProvenanceSource = "operator"
	ProvenanceSourceAgent     ProvenanceSource = "agent"
	ProvenanceSourceMigration ProvenanceSource = "migration"
)

// Provenance records the source and author of a semantic edge claim.
type Provenance struct {
	Source    ProvenanceSource `json:"source"`
	Actor     string           `json:"actor"`
	CreatedAt time.Time        `json:"created_at"`
}

// SemanticEdge is an authored claim between two nodes. It is a representation
// type only; persistence and derived graph projections are separate concerns.
// Every field is serialized, including zero values, so JSON preserves the
// distinction between an absent optional time and an explicitly present one.
type SemanticEdge struct {
	From         NodeRef    `json:"from"`
	To           NodeRef    `json:"to"`
	RelationType string     `json:"relation_type"`
	Provenance   Provenance `json:"provenance"`
	Confidence   float64    `json:"confidence"`
	Evidence     []string   `json:"evidence"`
	ValidFrom    time.Time  `json:"valid_from"`
	ValidUntil   *time.Time `json:"valid_until"`
	Retracted    bool       `json:"retracted"`
}

// ClassedSemanticEdge pairs a stored claim with its storage class. The class
// is a storage-band attribute rather than part of the claim, so it is not a
// field of SemanticEdge: an authored claim round-trips through JSON without
// one, and only the storage boundary (write requests, read rows) carries it.
// SemanticEdge is embedded so its fields read through without an extra hop.
type ClassedSemanticEdge struct {
	SemanticEdge
	Class EdgeClass `json:"class"`
}

// NewSemanticEdge validates edge and returns a validated edge value.
func NewSemanticEdge(edge SemanticEdge) (*SemanticEdge, error) {
	if err := edge.Validate(); err != nil {
		return nil, err
	}
	return &edge, nil
}

// Validate enforces the invariants required for an authored semantic edge.
func (e SemanticEdge) Validate() error {
	if err := validateSemanticNodeRef(e.From, "from"); err != nil {
		return err
	}
	if err := validateSemanticNodeRef(e.To, "to"); err != nil {
		return err
	}
	if math.IsNaN(e.Confidence) || e.Confidence < 0 || e.Confidence > 1 {
		return fmt.Errorf("palace: semantic edge confidence %v is outside [0,1]", e.Confidence)
	}
	switch e.Provenance.Source {
	case ProvenanceSourceOperator, ProvenanceSourceAgent, ProvenanceSourceMigration:
	default:
		return fmt.Errorf("palace: semantic edge provenance source %q is unknown", e.Provenance.Source)
	}
	if e.ValidFrom.IsZero() {
		return fmt.Errorf("palace: semantic edge valid-from time is required")
	}
	if e.ValidUntil != nil && e.ValidFrom.After(*e.ValidUntil) {
		return fmt.Errorf("palace: semantic edge valid-from time is after valid-until time")
	}
	return nil
}

// validateSemanticNodeRef applies the NewNodeRef construction rules to an
// endpoint that arrived as a struct literal rather than through NewNodeRef.
// endpoint names the field for the error message ("from" or "to").
func validateSemanticNodeRef(ref NodeRef, endpoint string) error {
	parts := []struct {
		name  string
		value string
	}{
		{name: "namespace", value: ref.Namespace},
		{name: "kind", value: ref.Kind},
		{name: "stableID", value: ref.StableID},
	}
	for _, part := range parts {
		if part.value == "" {
			return fmt.Errorf("palace: semantic edge %s reference %s must not be empty", endpoint, part.name)
		}
		if strings.Contains(part.value, nodeRefSeparator) {
			return fmt.Errorf("palace: semantic edge %s reference %s contains reserved separator", endpoint, part.name)
		}
		for _, r := range part.value {
			if unicode.IsControl(r) {
				return fmt.Errorf("palace: semantic edge %s reference %s contains control character", endpoint, part.name)
			}
		}
	}
	return nil
}
