package palace

// Provenance: ported from gormlin-app internal/palace/similarity_reciprocal_test.go
// at commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21).
// contracts/catalog/palace-port-manifest.v1.md §6. Ref type only: MemoryRef
// becomes a bare int64 (similarity_types.go).

import (
	"reflect"
	"testing"
)

func similarityTestNeighborhood(source int64, targets ...int64) SimilarityNeighborhood {
	records := make([]SimilarityRecord, 0, len(targets))
	for _, target := range targets {
		records = append(records, SimilarityRecord{Target: target})
	}
	return SimilarityNeighborhood{Source: source, Records: records}
}

func cloneSimilarityNeighborhoodsForTest(nbs []SimilarityNeighborhood) []SimilarityNeighborhood {
	if nbs == nil {
		return nil
	}
	clone := make([]SimilarityNeighborhood, len(nbs))
	copy(clone, nbs)
	for i := range clone {
		if nbs[i].Records != nil {
			clone[i].Records = make([]SimilarityRecord, len(nbs[i].Records))
			copy(clone[i].Records, nbs[i].Records)
		}
	}
	return clone
}

type similarityTestPair struct {
	source int64
	target int64
}

func reciprocalFlags(nbs []SimilarityNeighborhood) map[similarityTestPair]bool {
	flags := make(map[similarityTestPair]bool)
	for _, nb := range nbs {
		for _, record := range nb.Records {
			flags[similarityTestPair{source: nb.Source, target: record.Target}] = record.Reciprocal
		}
	}
	return flags
}

func TestMarkReciprocalHubHonorsCappedAdmittedSets(t *testing.T) {
	var hub, mutualA, mutualB, asymmetricA, asymmetricB int64 = 1, 2, 3, 4, 5

	// The hub is a target in four neighborhoods, but its own TopK-capped
	// posting list admits only mutualA and mutualB back.
	input := []SimilarityNeighborhood{
		similarityTestNeighborhood(hub, mutualA, mutualB),
		similarityTestNeighborhood(mutualA, hub),
		similarityTestNeighborhood(mutualB, hub),
		similarityTestNeighborhood(asymmetricA, hub),
		similarityTestNeighborhood(asymmetricB, hub),
	}
	input[3].Records[0].Reciprocal = true // stale state must be cleared.
	before := cloneSimilarityNeighborhoodsForTest(input)

	marked := MarkReciprocal(input)
	want := map[similarityTestPair]bool{
		{source: hub, target: mutualA}:     true,
		{source: hub, target: mutualB}:     true,
		{source: mutualA, target: hub}:     true,
		{source: mutualB, target: hub}:     true,
		{source: asymmetricA, target: hub}: false,
		{source: asymmetricB, target: hub}: false,
	}
	if got := reciprocalFlags(marked); !reflect.DeepEqual(got, want) {
		t.Fatalf("reciprocal flags = %#v, want %#v", got, want)
	}
	if !reflect.DeepEqual(input, before) {
		t.Fatalf("MarkReciprocal mutated input: got %#v, want %#v", input, before)
	}

	// Repeating the pure projection must produce the same result.
	if again := MarkReciprocal(input); !reflect.DeepEqual(again, marked) {
		t.Fatalf("repeated marking changed output: first=%#v second=%#v", marked, again)
	}
}

func TestMarkReciprocalSymmetricPairMarksBothDirections(t *testing.T) {
	var left, right int64 = 1, 2
	marked := MarkReciprocal([]SimilarityNeighborhood{
		similarityTestNeighborhood(left, right),
		similarityTestNeighborhood(right, left),
	})

	for pair, reciprocal := range reciprocalFlags(marked) {
		if !reciprocal {
			t.Errorf("pair %#v was not marked reciprocal", pair)
		}
	}
}

func TestMarkReciprocalMissingTargetNeighborhoodIsNotReciprocal(t *testing.T) {
	var source, missing int64 = 1, 2
	input := []SimilarityNeighborhood{similarityTestNeighborhood(source, missing)}
	input[0].Records[0].Reciprocal = true // stale state must not survive.

	marked := MarkReciprocal(input)
	if got := marked[0].Records[0].Reciprocal; got {
		t.Fatal("record with no target neighborhood was marked reciprocal")
	}
}

func TestMarkReciprocalEmptyInput(t *testing.T) {
	if got := MarkReciprocal(nil); got != nil {
		t.Fatalf("empty input result = %#v, want nil", got)
	}
}

func TestFilterSimilarityNeighborhoodsRequiresReciprocal(t *testing.T) {
	var left, right, asymmetric int64 = 1, 2, 3
	input := []SimilarityNeighborhood{
		similarityTestNeighborhood(left, right, asymmetric),
		similarityTestNeighborhood(right, left),
		similarityTestNeighborhood(asymmetric),
	}

	filtered := FilterSimilarityNeighborhoods(input, SimilarityPolicy{RequireReciprocal: true})
	want := []SimilarityNeighborhood{
		{Source: left, Records: []SimilarityRecord{{Target: right, Reciprocal: true}}},
		{Source: right, Records: []SimilarityRecord{{Target: left, Reciprocal: true}}},
		similarityTestNeighborhood(asymmetric),
	}
	if !reflect.DeepEqual(filtered, want) {
		t.Fatalf("filtered neighborhoods = %#v, want %#v", filtered, want)
	}
}

func TestFilterSimilarityNeighborhoodsZeroPolicyIsNoOp(t *testing.T) {
	input := []SimilarityNeighborhood{
		similarityTestNeighborhood(1, 2),
	}
	input[0].Records[0].Reciprocal = true
	before := cloneSimilarityNeighborhoodsForTest(input)

	filtered := FilterSimilarityNeighborhoods(input, SimilarityPolicy{})
	if !reflect.DeepEqual(filtered, before) {
		t.Fatalf("zero policy changed neighborhoods: got %#v, want %#v", filtered, before)
	}
	filtered[0].Records[0].Reciprocal = false
	if !reflect.DeepEqual(input, before) {
		t.Fatalf("zero-policy result aliases input: input=%#v, want %#v", input, before)
	}
}
