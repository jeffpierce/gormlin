// ported from gormlin-app internal/palace/citation_archive_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Ports with MemoryRef.DB renamed to MemoryRef.Database and
// NewCitationIndex renamed to newCitationIndex. Assertions unchanged.
package palace

import (
	"reflect"
	"testing"
)

func cloneCitationRefMap(source map[MemoryRef][]MemoryRef) map[MemoryRef][]MemoryRef {
	clone := make(map[MemoryRef][]MemoryRef, len(source))
	for key, refs := range source {
		clone[key] = append([]MemoryRef(nil), refs...)
	}
	return clone
}

// citationVisibleForTest is the archive filter as a citation query applies it:
// the live visibleLocked check under the read lock.
func citationVisibleForTest(ci *CitationIndex, src MemoryRef, opts CitationQueryOptions) bool {
	ci.mu.RLock()
	defer ci.mu.RUnlock()
	return ci.visibleLocked(src, opts)
}

func TestCitationArchiveRetainsPostingsAndRestoresVisibility(t *testing.T) {
	ci := newCitationIndex()
	source := MemoryRef{Database: "gormlin", ID: 17}
	target := MemoryRef{Database: "gormlin", ID: 3}
	secondTarget := MemoryRef{Database: "prime", ID: 9}

	ci.forward[source] = []MemoryRef{target, secondTarget}
	ci.backlinks[target] = []MemoryRef{source}
	ci.backlinks[secondTarget] = []MemoryRef{source}
	forwardBefore := cloneCitationRefMap(ci.forward)
	backlinksBefore := cloneCitationRefMap(ci.backlinks)

	if !citationVisibleForTest(ci, source, CitationQueryOptions{}) {
		t.Fatal("unarchived source should be visible")
	}

	ci.SetArchived(source, true)
	if !ci.IsArchivedSource(source) {
		t.Fatal("source should be archived")
	}
	if citationVisibleForTest(ci, source, CitationQueryOptions{}) {
		t.Fatal("archived source should be hidden by default")
	}
	if !citationVisibleForTest(ci, source, CitationQueryOptions{IncludeArchived: true}) {
		t.Fatal("IncludeArchived should reveal an archived source")
	}

	if !reflect.DeepEqual(ci.forward, forwardBefore) {
		t.Fatalf("archive changed forward postings: before=%v after=%v", forwardBefore, ci.forward)
	}
	if !reflect.DeepEqual(ci.backlinks, backlinksBefore) {
		t.Fatalf("archive changed backlinks: before=%v after=%v", backlinksBefore, ci.backlinks)
	}
	t.Log("positive control: archived source is hidden while IncludeArchived reveals it")

	ci.SetArchived(source, false)
	if ci.IsArchivedSource(source) {
		t.Fatal("source should be unarchived")
	}
	if _, ok := ci.archived[source]; ok {
		t.Fatal("unarchiving should delete the archived marker")
	}
	if !citationVisibleForTest(ci, source, CitationQueryOptions{}) {
		t.Fatal("unarchived source should be visible again")
	}
	if !reflect.DeepEqual(ci.forward, forwardBefore) {
		t.Fatalf("unarchive changed forward postings: before=%v after=%v", forwardBefore, ci.forward)
	}
	if !reflect.DeepEqual(ci.backlinks, backlinksBefore) {
		t.Fatalf("unarchive changed backlinks: before=%v after=%v", backlinksBefore, ci.backlinks)
	}
}

func TestCitationArchiveUnknownSourceIsVisible(t *testing.T) {
	ci := newCitationIndex()
	unknown := MemoryRef{Database: "missing", ID: 404}

	if !citationVisibleForTest(ci, unknown, CitationQueryOptions{}) {
		t.Fatal("unknown source should be visible when it is not archived")
	}
	t.Log("positive control: unknown, unarchived source is visible")
}
