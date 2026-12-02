package palacecitations

// request_test.go — the one drift guard this leaf genuinely needs.
//
// Gormlin-native; nothing ported.
//
// WHY IT EXISTS. The sibling similarity leaf PROMOTES the seam's request struct, so
// a field added to the seam reaches its decoder with no edit and cannot be lost. This
// leaf cannot do that: internal/seam/palace_citations.go declares ONE query struct for
// multiple actions, so request.go decodes into a per-action struct and HAND-MAPS the
// result onto the seam query (see that file's header for why the partition is worth
// the hand-mapping). A hand-mapping is exactly where a later seam field goes missing:
// it would compile, every test that does not name that field would pass, and the
// projection would silently receive its zero value.
//
// So this file walks seam.PalaceCitationsQuery's own fields and asserts that each one
// is either carried by an action or deliberately accounted for. A field added to the
// seam and forgotten in decodeQuery fails here instead of becoming a zero at runtime.
//
// It asserts nothing about the VALUES of the bounds those fields carry: the scope
// bound, the memory id, the limit and the archive filter are internal/palace's.

import (
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// carriedBy names, per seam field, which actions are expected to carry it. An action
// listed here must reach the projection with that field set; an action absent from a
// field's list must REFUSE the field rather than ignore it, which the family test's
// partition table covers from the other side.
var carriedBy = map[string][]string{
	"Action":          {actionForward, actionBacklinks, actionStats, actionDrift, actionDangling},
	"Databases":       {actionForward, actionBacklinks, actionStats, actionDrift, actionDangling},
	"Database":        {actionForward, actionBacklinks},
	"MemoryID":        {actionForward, actionBacklinks},
	"IncludeArchived": {actionBacklinks},
	"Limit":           {actionForward, actionBacklinks, actionDrift, actionDangling},
	"Cursor":          {actionForward, actionBacklinks, actionDrift, actionDangling},
}

// EVERY SEAM FIELD IS ACCOUNTED FOR. This is the guard: a field added to
// seam.PalaceCitationsQuery with no entry above fails here, which is the prompt to
// decide which actions carry it and to map it in decodeQuery.
func TestEverySeamQueryFieldIsAccountedForByAnAction(t *testing.T) {
	shape := reflect.TypeOf(seam.PalaceCitationsQuery{})
	for index := 0; index < shape.NumField(); index++ {
		name := shape.Field(index).Name
		if _, known := carriedBy[name]; !known {
			t.Errorf("seam.PalaceCitationsQuery.%s is not accounted for in request.go's "+
				"hand-mapping; decide which actions carry it and map it in decodeQuery, "+
				"or the projection will silently receive its zero value", name)
		}
	}
	// And the reverse: a name here that the seam no longer has is a stale expectation.
	for name := range carriedBy {
		if _, ok := shape.FieldByName(name); !ok {
			t.Errorf("carriedBy names %q, which seam.PalaceCitationsQuery no longer has", name)
		}
	}
}

// AND EACH CARRIED FIELD ACTUALLY ARRIVES NON-ZERO. The table above is a claim; this
// drives decodeQuery with a payload setting every field that action carries, and reads
// the mapped seam query back field by field. A field dropped from the hand-mapping
// arrives as its zero value and fails here by name.
func TestEachActionCarriesItsOwnFieldsOntoTheSeamQuery(t *testing.T) {
	for action, arguments := range map[string]string{
		actionForward: `{"action":"forward","databases":["prime"],"database":"prime",` +
			`"memory_id":164,"limit":7,"cursor":"c1"}`,
		actionBacklinks: `{"action":"backlinks","databases":["prime"],"database":"prime",` +
			`"memory_id":164,"include_archived":true,"limit":7,"cursor":"c1"}`,
		actionStats:    `{"action":"stats","databases":["prime"]}`,
		actionDrift:    `{"action":"drift","databases":["prime"],"limit":7,"cursor":"c1"}`,
		actionDangling: `{"action":"dangling","databases":["prime"],"limit":7,"cursor":"c1"}`,
	} {
		query, err := decodeQuery([]byte(arguments), action)
		if err != nil {
			t.Fatalf("%s: decodeQuery refused its own shape: %v", action, err)
		}
		value := reflect.ValueOf(query)
		for name, actions := range carriedBy {
			carried := false
			for _, candidate := range actions {
				if candidate == action {
					carried = true
				}
			}
			field := value.FieldByName(name)
			if carried && field.IsZero() {
				t.Errorf("%s: seam field %s arrived zero; the hand-mapping dropped it", action, name)
			}
			if !carried && !field.IsZero() {
				t.Errorf("%s: seam field %s arrived set, but this action does not carry it", action, name)
			}
		}
	}
}

// The scope slice is COPIED, not aliased to the decoder's backing array. A projection
// that held the decoder's slice could see it change under a caller that reuses the
// buffer, and a scope is the denominator of every conclusion this projection draws.
func TestTheScopeSliceIsCopiedRatherThanAliased(t *testing.T) {
	raw := []byte(`{"action":"stats","databases":["prime","handoff"]}`)
	query, err := decodeQuery(raw, actionStats)
	if err != nil {
		t.Fatalf("decodeQuery: %v", err)
	}
	if len(query.Databases) != 2 {
		t.Fatalf("scope = %v, want two names", query.Databases)
	}
	// A second decode of the same bytes must not share storage with the first.
	second, err := decodeQuery(raw, actionStats)
	if err != nil {
		t.Fatalf("decodeQuery: %v", err)
	}
	second.Databases[0] = "mutated"
	if query.Databases[0] != "prime" {
		t.Fatal("two decoded scopes share backing storage; one caller can rewrite another's scope")
	}
}

// An ABSENT scope stays nil rather than becoming an empty slice, so internal/palace's
// own "must name at least one database" refusal sees absence as absence rather than as
// an empty list this leaf substituted.
func TestAnAbsentScopeStaysNil(t *testing.T) {
	query, err := decodeQuery([]byte(`{"action":"stats"}`), actionStats)
	if err != nil {
		t.Fatalf("decodeQuery: %v", err)
	}
	if query.Databases != nil {
		t.Fatalf("an absent scope became %#v; the projection must see absence", query.Databases)
	}
}
