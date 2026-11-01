// ported from gormlin-app internal/palace/graph_edge_class.go @ db473fe6225d9a91db429be4e9971df576db17d7
// ported 2026-09-21
// seam adaptation: methods on W's existing EdgeClass int from types.go
// (ruling 35) rather than a second declaration of the type or its four
// class constants. The quarry's EdgeClass is a closed enum starting at 1
// with no valid zero; W's EdgeClass adds EdgeClassUnclassified = 0 as a real,
// storable legacy value, so this file names it too rather than leaving it
// unrepresentable.
// divergences: R35 EdgeClass and its constants are declared once in types.go
// by the Store owner; this file adds no constant, only behavior. The enum
// stays open at the storage boundary per palace-graph-query.v1.md, so
// String reports "class_<n>" (the stored number) for any value outside the frozen five rather
// than panicking or refusing — matching graph_query.go's own graphClassName
// — but Parse/UnmarshalJSON accept only the five canonical names: "class_<n>"
// is a report-only label, never a decodable wire value, so a
// legacy/unregistered numeric class stays visible for reads without ever
// being reconstructable from untrusted input.
package palace

import (
	"encoding/json"
	"fmt"
)

const (
	edgeClassUnclassifiedName = "unclassified"
	edgeClassSemanticName     = "semantic"
	edgeClassCitationName     = "citation"
	edgeClassSimilarityName   = "similarity"
	edgeClassSuggestionName   = "suggestion"
)

// String returns the stable wire name for a class the frozen table names,
// "unclassified" for the zero value, and "class_<n>" for any other value —
// the open-enum rule graph_query.go's graphClassName already applies to
// read wire shapes, restated here as a method every leaf can call.
func (c EdgeClass) String() string {
	switch c {
	case EdgeClassUnclassified:
		return edgeClassUnclassifiedName
	case EdgeClassSemantic:
		return edgeClassSemanticName
	case EdgeClassCitation:
		return edgeClassCitationName
	case EdgeClassSimilarity:
		return edgeClassSimilarityName
	case EdgeClassSuggestion:
		return edgeClassSuggestionName
	default:
		return fmt.Sprintf("class_%d", int(c))
	}
}

// ParseEdgeClass parses one of the five canonical class names, including
// "unclassified" for W's real zero value. Unrecognized names, including the
// report-only "class_<n>" label, are errors rather than a guessed or invented class.
func ParseEdgeClass(raw string) (EdgeClass, error) {
	switch raw {
	case edgeClassUnclassifiedName:
		return EdgeClassUnclassified, nil
	case edgeClassSemanticName:
		return EdgeClassSemantic, nil
	case edgeClassCitationName:
		return EdgeClassCitation, nil
	case edgeClassSimilarityName:
		return EdgeClassSimilarity, nil
	case edgeClassSuggestionName:
		return EdgeClassSuggestion, nil
	default:
		return 0, fmt.Errorf("unknown edge class %q", raw)
	}
}

// IsDerived reports whether the class is a rebuildable projection rather
// than an authored claim. Unclassified is neither: it is unlabeled legacy
// data, not a derived one.
func (c EdgeClass) IsDerived() bool {
	return c == EdgeClassCitation || c == EdgeClassSimilarity
}

// IsWritableClaim reports whether the class may carry an authored claim.
// Only EdgeClassSemantic ever does; unclassified rows in particular are
// never promoted to a claim by this method or any caller of it.
func (c EdgeClass) IsWritableClaim() bool {
	return c == EdgeClassSemantic
}

// MarshalJSON encodes every class, known or not, as its String() name. The
// enum is open at storage, so a legacy or unregistered value still produces
// valid, inspectable wire output ("class_<n>") instead of an encode failure.
func (c EdgeClass) MarshalJSON() ([]byte, error) {
	return json.Marshal(c.String())
}

// UnmarshalJSON accepts only the five canonical names ParseEdgeClass knows.
// "class_<n>" and any other string are refused: the open enum keeps an
// unregistered class visible for reads, but it is never something a wire
// payload can ask this type to become.
func (c *EdgeClass) UnmarshalJSON(data []byte) error {
	if c == nil {
		return fmt.Errorf("cannot unmarshal edge class into nil receiver")
	}
	var raw string
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("edge class must be a string: %w", err)
	}
	parsed, err := ParseEdgeClass(raw)
	if err != nil {
		return err
	}
	*c = parsed
	return nil
}
