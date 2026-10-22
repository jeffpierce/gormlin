// ported from gormlin-app internal/palace/graph_node_ref.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: none; ports verbatim. Declared once here per ruling R41 and
// imported by graph context (crosslink) and citations; neither redeclares it.
package palace

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode"
)

const nodeRefSeparator = "/"

// NodeRef identifies a graph node independently of the storage adapter that
// owns it. StableID is opaque here; an adapter may use a database-qualified
// identifier such as "gormlin:301".
//
// The fields are strings so NodeRef remains comparable and can be used as a
// map key. Construct values with NewNodeRef when validation is required.
type NodeRef struct {
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	StableID  string `json:"stable_id"`
}

// NewNodeRef constructs a validated graph node reference.
func NewNodeRef(namespace, kind, stableID string) (NodeRef, error) {
	parts := []struct {
		name  string
		value string
	}{
		{name: "namespace", value: namespace},
		{name: "kind", value: kind},
		{name: "stableID", value: stableID},
	}

	for _, part := range parts {
		if part.value == "" {
			return NodeRef{}, fmt.Errorf("node ref %s must not be empty", part.name)
		}
		if strings.Contains(part.value, nodeRefSeparator) {
			return NodeRef{}, fmt.Errorf("node ref %s contains reserved separator %q", part.name, nodeRefSeparator)
		}
		for _, r := range part.value {
			if unicode.IsControl(r) {
				return NodeRef{}, fmt.Errorf("node ref %s contains control character", part.name)
			}
		}
	}

	return NodeRef{Namespace: namespace, Kind: kind, StableID: stableID}, nil
}

// String returns the canonical namespace/kind/stableID representation.
func (ref NodeRef) String() string {
	return ref.Namespace + nodeRefSeparator + ref.Kind + nodeRefSeparator + ref.StableID
}

// ParseNodeRef parses the canonical String representation of a NodeRef.
func ParseNodeRef(value string) (NodeRef, error) {
	parts := strings.Split(value, nodeRefSeparator)
	if len(parts) != 3 {
		return NodeRef{}, fmt.Errorf("invalid node ref %q: want namespace/kind/stableID", value)
	}
	return NewNodeRef(parts[0], parts[1], parts[2])
}

type nodeRefJSON struct {
	Namespace string `json:"namespace"`
	Kind      string `json:"kind"`
	StableID  string `json:"stable_id"`
}

// MarshalJSON emits a stable object shape and rejects values that were not
// created through NewNodeRef (the fields remain exported for value semantics).
func (ref NodeRef) MarshalJSON() ([]byte, error) {
	validated, err := NewNodeRef(ref.Namespace, ref.Kind, ref.StableID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(nodeRefJSON{
		Namespace: validated.Namespace,
		Kind:      validated.Kind,
		StableID:  validated.StableID,
	})
}

// UnmarshalJSON decodes the stable object shape and applies the same
// validation as NewNodeRef.
func (ref *NodeRef) UnmarshalJSON(data []byte) error {
	if ref == nil {
		return fmt.Errorf("cannot unmarshal node ref into nil receiver")
	}

	var wire nodeRefJSON
	if err := json.Unmarshal(data, &wire); err != nil {
		return fmt.Errorf("decode node ref: %w", err)
	}
	validated, err := NewNodeRef(wire.Namespace, wire.Kind, wire.StableID)
	if err != nil {
		return fmt.Errorf("decode node ref: %w", err)
	}
	*ref = validated
	return nil
}
