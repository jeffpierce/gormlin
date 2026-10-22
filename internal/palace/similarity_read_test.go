package palace

// Provenance: ported (read cases only) from gormlin-app
// internal/palace/similarity_record_test.go at commit
// db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6.
// TestSimilarityIndex_NeighborhoodFiltersCopiesAndOrders is the only
// case that ports: its filtering/ordering/copy assertions are unchanged, now
// exercised against the pure similarityVisibleRecords function
// (similarity_read.go) instead of a *SimilarityIndex method, with an
// explicit archived map replacing SetArchived. Every MemoryRef{DB,ID} target
// becomes a bare int64 that preserves the original DB-then-ID tie order
// exactly (the tied 0.95 pair was alpha:1 < alpha:3, so those become targets
// 1 and 3). TestSimilarityIndex_RevisionGuard, _RemoveMemoryCleansBothDirections
// and _ConcurrentAccess do not port: they exercise SetNeighborhood, RemoveMemory
// and the revision map, none of which is admitted — a projection never writes
// (palace-similarity.v1.md, "State ownership").

import (
	"reflect"
	"testing"
)

func TestSimilarityVisibleRecordsFiltersOrdersAndCopies(t *testing.T) {
	var source int64 = 10
	var archivedTarget int64 = 4
	records := []SimilarityRecord{
		{Target: 2, Score: 0.80, Rank: 8, Reciprocal: true},
		{Target: 3, Score: 0.95, Rank: 3},
		{Target: 1, Score: 0.95, Rank: 1, Reciprocal: true},
		{Target: 5, Score: 0.70, Rank: 5, Reciprocal: true},
		{Target: archivedTarget, Score: 0.99, Rank: 4, Reciprocal: true},
	}
	archived := map[int64]bool{archivedTarget: true}

	activeOrdered := []SimilarityRecord{records[2], records[1], records[0], records[3]}
	cases := []struct {
		name string
		opts SimilarityQueryOptions
		want []SimilarityRecord
	}{
		{name: "default", want: activeOrdered},
		{name: "minimum score", opts: SimilarityQueryOptions{MinScore: 0.9}, want: []SimilarityRecord{records[2], records[1]}},
		{name: "reciprocal only", opts: SimilarityQueryOptions{ReciprocalOnly: true}, want: []SimilarityRecord{records[2], records[0], records[3]}},
		{name: "limit", opts: SimilarityQueryOptions{Limit: 2}, want: []SimilarityRecord{records[2], records[1]}},
		{name: "include archived", opts: SimilarityQueryOptions{IncludeArchived: true}, want: []SimilarityRecord{records[4], records[2], records[1], records[0], records[3]}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := similarityVisibleRecords(source, records, archived, tc.opts)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("similarityVisibleRecords(%#v) = %#v, want %#v", tc.opts, got, tc.want)
			}
		})
	}

	got := similarityVisibleRecords(source, records, archived, SimilarityQueryOptions{})
	got[0].Target = 99
	got[1].Score = -1
	got = append(got, SimilarityRecord{Target: 100})
	if reread := similarityVisibleRecords(source, records, archived, SimilarityQueryOptions{}); !reflect.DeepEqual(reread, activeOrdered) {
		t.Fatalf("reread after mutating returned records = %#v, want %#v", reread, activeOrdered)
	}
}

func TestSimilarityVisibleRecordsHidesArchivedSource(t *testing.T) {
	var source, target int64 = 1, 2
	records := []SimilarityRecord{{Target: target, Score: 0.9, Rank: 1, Reciprocal: true, Margin: 0.2}}
	want := []SimilarityRecord{records[0]}

	if got := similarityVisibleRecords(source, records, nil, SimilarityQueryOptions{}); !reflect.DeepEqual(got, want) {
		t.Fatalf("unarchived source = %#v, want %#v", got, want)
	}

	archivedSource := map[int64]bool{source: true}
	if got := similarityVisibleRecords(source, records, archivedSource, SimilarityQueryOptions{}); got != nil {
		t.Fatalf("archived source remained visible = %#v, want nil", got)
	}
	if got := similarityVisibleRecords(source, records, archivedSource, SimilarityQueryOptions{IncludeArchived: true}); !reflect.DeepEqual(got, want) {
		t.Fatalf("IncludeArchived for archived source = %#v, want %#v", got, want)
	}
}

func TestSimilarityVisibleRecordsHidesArchivedTarget(t *testing.T) {
	var source, target int64 = 1, 2
	records := []SimilarityRecord{{Target: target, Score: 0.9}}
	archivedTarget := map[int64]bool{target: true}

	if got := similarityVisibleRecords(source, records, archivedTarget, SimilarityQueryOptions{}); got != nil {
		t.Fatalf("archived target remained visible = %#v, want nil", got)
	}
	if got := similarityVisibleRecords(source, records, archivedTarget, SimilarityQueryOptions{IncludeArchived: true}); len(got) != 1 {
		t.Fatalf("IncludeArchived after archive = %#v, want the one posting", got)
	}
}
