// ported from gormlin-app internal/palace/citation_stats_test.go @ db473fe6225d9a91db429be4e9971df576db17d7
//
// Divergences: the fixture drops the revision map (SetForward no longer
// tracks one); Stats takes an extra CitationQuarantineStatus argument
// instead of folding a quarantined count out of ResolveTotals, and
// ResolveTotals itself gains OutOfScope.
package palace

import (
	"bytes"
	"encoding/json"
	"sort"
	"testing"
)

func TestCitationStatsExactCounts(t *testing.T) {
	ci := citationStatsFixture()
	got := ci.Stats(ResolveTotals{
		Dangling:        3,
		OutOfScope:      6,
		SelfRefsSkipped: 4,
	}, CitationQuarantineNotObserved)
	want := CitationStats{
		Sources:         2,
		Targets:         2,
		Postings:        2,
		CrossDB:         1,
		Dangling:        3,
		OutOfScope:      6,
		SelfRefsSkipped: 4,
		ArchivedSources: 1,
		Quarantined:     CitationQuarantineNotObserved,
	}
	if got != want {
		t.Fatalf("Stats() = %#v, want %#v", got, want)
	}
	t.Logf("positive control: non-empty fixture produced %#v", got)
}

func TestCitationStatsEmptyIndex(t *testing.T) {
	got := newCitationIndex().Stats(ResolveTotals{}, "")
	if got != (CitationStats{}) {
		t.Fatalf("Stats() on empty index = %#v, want all zero", got)
	}
}

func TestCitationStatsPreservesMaps(t *testing.T) {
	ci := citationStatsFixture()
	before := citationStatsMapBytes(ci)

	_ = ci.Stats(ResolveTotals{Dangling: 7, SelfRefsSkipped: 8}, CitationQuarantineNotObserved)

	after := citationStatsMapBytes(ci)
	if !bytes.Equal(before, after) {
		t.Fatalf("index maps changed across Stats(): before=%s after=%s", before, after)
	}
}

func citationStatsFixture() *CitationIndex {
	ci := newCitationIndex()
	activeSource := MemoryRef{Database: "gormlin", ID: 10}
	archivedSource := MemoryRef{Database: "archive", ID: 20}
	sameDBTarget := MemoryRef{Database: "gormlin", ID: 11}
	crossDBTarget := MemoryRef{Database: "gormlin", ID: 21}
	emptySource := MemoryRef{Database: "gormlin", ID: 99}
	emptyTarget := MemoryRef{Database: "gormlin", ID: 98}

	ci.forward[activeSource] = []MemoryRef{sameDBTarget}
	ci.forward[archivedSource] = []MemoryRef{crossDBTarget}
	ci.forward[emptySource] = nil
	ci.backlinks[sameDBTarget] = []MemoryRef{activeSource}
	ci.backlinks[crossDBTarget] = []MemoryRef{archivedSource}
	ci.backlinks[emptyTarget] = nil
	ci.archived[archivedSource] = true
	return ci
}

type citationStatsPostingEntry struct {
	Key    MemoryRef   `json:"key"`
	Values []MemoryRef `json:"values"`
}

type citationStatsArchivedEntry struct {
	Key      MemoryRef `json:"key"`
	Archived bool      `json:"archived"`
}

type citationStatsMapSnapshot struct {
	Forward   []citationStatsPostingEntry  `json:"forward"`
	Backlinks []citationStatsPostingEntry  `json:"backlinks"`
	Archived  []citationStatsArchivedEntry `json:"archived"`
}

func citationStatsMapBytes(ci *CitationIndex) []byte {
	ci.mu.RLock()
	defer ci.mu.RUnlock()

	snapshot := citationStatsMapSnapshot{
		Forward:   citationStatsPostingEntries(ci.forward),
		Backlinks: citationStatsPostingEntries(ci.backlinks),
		Archived:  citationStatsArchivedEntries(ci.archived),
	}
	b, err := json.Marshal(snapshot)
	if err != nil {
		panic(err)
	}
	return b
}

func citationStatsPostingEntries(values map[MemoryRef][]MemoryRef) []citationStatsPostingEntry {
	entries := make([]citationStatsPostingEntry, 0, len(values))
	for key, refs := range values {
		entries = append(entries, citationStatsPostingEntry{
			Key:    key,
			Values: append([]MemoryRef(nil), refs...),
		})
	}
	sort.Slice(entries, func(i, j int) bool {
		return citationStatsRefLess(entries[i].Key, entries[j].Key)
	})
	return entries
}

func citationStatsArchivedEntries(values map[MemoryRef]bool) []citationStatsArchivedEntry {
	entries := make([]citationStatsArchivedEntry, 0, len(values))
	for key, archived := range values {
		entries = append(entries, citationStatsArchivedEntry{Key: key, Archived: archived})
	}
	sort.Slice(entries, func(i, j int) bool {
		return citationStatsRefLess(entries[i].Key, entries[j].Key)
	})
	return entries
}

func citationStatsRefLess(left, right MemoryRef) bool {
	if left.Database != right.Database {
		return left.Database < right.Database
	}
	return left.ID < right.ID
}
