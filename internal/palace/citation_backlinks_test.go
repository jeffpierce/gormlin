// ported from gormlin-app internal/palace/citation_backlinks_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Ports with MemoryRef.DB renamed to MemoryRef.Database and
// NewCitationIndex renamed to newCitationIndex (package-internal now that
// CitationIndex is owned entirely by citation_projection.go). Assertions are
// otherwise unchanged.
package palace

import (
	"reflect"
	"testing"
)

func TestCitationBacklinksDeterministicOrderAndLimit(t *testing.T) {
	target := MemoryRef{Database: "target", ID: 7}
	want := []MemoryRef{
		{Database: "alpha", ID: 2},
		{Database: "alpha", ID: 11},
		{Database: "beta", ID: 1},
		{Database: "beta", ID: 3},
	}
	orders := [][]MemoryRef{
		{want[3], want[1], want[0], want[2]},
		{want[2], want[0], want[3], want[1]},
	}

	for i, order := range orders {
		ci := newCitationIndex()
		ci.backlinks[target] = append([]MemoryRef(nil), order...)

		got := ci.Backlinks(target, CitationQueryOptions{})
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("order %d: Backlinks() = %#v, want %#v", i, got, want)
		}

		limited := ci.Backlinks(target, CitationQueryOptions{Limit: 2})
		wantLimited := want[:2]
		if !reflect.DeepEqual(limited, wantLimited) {
			t.Fatalf("order %d: limited Backlinks() = %#v, want %#v", i, limited, wantLimited)
		}
	}
}

func TestCitationBacklinksArchivedSources(t *testing.T) {
	target := MemoryRef{Database: "target", ID: 7}
	active := MemoryRef{Database: "source", ID: 1}
	archived := MemoryRef{Database: "source", ID: 2}
	ci := newCitationIndex()
	ci.backlinks[target] = []MemoryRef{archived, active}
	ci.archived[archived] = true

	visible := ci.Backlinks(target, CitationQueryOptions{})
	wantVisible := []MemoryRef{active}
	if !reflect.DeepEqual(visible, wantVisible) {
		t.Fatalf("Backlinks() = %#v, want archived sources excluded: %#v", visible, wantVisible)
	}
	if got := ci.BacklinkCount(target, CitationQueryOptions{}); got != 1 {
		t.Fatalf("BacklinkCount() = %d, want 1 visible source", got)
	}

	withArchived := ci.Backlinks(target, CitationQueryOptions{IncludeArchived: true})
	wantWithArchived := []MemoryRef{active, archived}
	if !reflect.DeepEqual(withArchived, wantWithArchived) {
		t.Fatalf("Backlinks(IncludeArchived) = %#v, want %#v", withArchived, wantWithArchived)
	}
	if got := ci.BacklinkCount(target, CitationQueryOptions{IncludeArchived: true}); got != 2 {
		t.Fatalf("BacklinkCount(IncludeArchived) = %d, want 2", got)
	}
	t.Logf("positive control: IncludeArchived returned %d sources", len(withArchived))
}

func TestCitationBacklinksReturnsCopy(t *testing.T) {
	target := MemoryRef{Database: "target", ID: 7}
	source := MemoryRef{Database: "source", ID: 1}
	ci := newCitationIndex()
	ci.backlinks[target] = []MemoryRef{source}

	got := ci.Backlinks(target, CitationQueryOptions{})
	got[0] = MemoryRef{Database: "mutated", ID: 99}
	gotAgain := ci.Backlinks(target, CitationQueryOptions{})
	if want := []MemoryRef{source}; !reflect.DeepEqual(gotAgain, want) {
		t.Fatalf("Backlinks() aliases internal storage: second read = %#v, want %#v", gotAgain, want)
	}
}

func TestCitationBacklinksUnknownTarget(t *testing.T) {
	known := MemoryRef{Database: "target", ID: 7}
	unknown := MemoryRef{Database: "target", ID: 8}
	ci := newCitationIndex()
	ci.backlinks[known] = []MemoryRef{{Database: "source", ID: 1}}

	positive := ci.Backlinks(known, CitationQueryOptions{})
	if len(positive) != 1 || ci.BacklinkCount(known, CitationQueryOptions{}) != 1 {
		t.Fatalf("positive control: known target = %#v, count %d; want one source", positive, ci.BacklinkCount(known, CitationQueryOptions{}))
	}
	t.Logf("positive control: known target returned %#v and count %d", positive, len(positive))

	if got := ci.Backlinks(unknown, CitationQueryOptions{}); got != nil {
		t.Fatalf("Backlinks(unknown) = %#v, want nil", got)
	}
	if got := ci.BacklinkCount(unknown, CitationQueryOptions{}); got != 0 {
		t.Fatalf("BacklinkCount(unknown) = %d, want 0", got)
	}
}
