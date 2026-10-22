package palace

// Provenance: ported from gormlin-app internal/palace/anchor_index_test.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Same header
// as recall_anchor_index.go. Adaptation: incremental-vs-rebuild equivalence
// cases are dropped along with Set/Update/Delete; the deterministic-rebuild
// and lookup cases port using []Memory pools instead of []*Memory.

import (
	"bytes"
	"encoding/gob"
	"reflect"
	"testing"
)

func TestAnchorIndexLookupIsStableAcrossKinds(t *testing.T) {
	idx := NewAnchorIndex()
	idx.Rebuild([]Memory{
		{ID: 9, Content: "gormlin:9 refreshLeaseForTenant"},
		{ID: 2, Content: "TIX-2"},
		{ID: 5, Content: "gormlin:9"},
	})

	for run := 0; run < 10; run++ {
		got := idx.Lookup([]Anchor{
			{Kind: AnchorKindTicket, Normalized: "TIX-2"},
			{Kind: AnchorKindDBID, Normalized: "gormlin:9"},
		})
		if !reflect.DeepEqual(got, []int64{2, 5, 9}) {
			t.Fatalf("run %d: union lookup = %v, want [2 5 9]", run, got)
		}
	}

	if got := idx.LookupKind(AnchorKindDBID, "GORMLIN:9"); !reflect.DeepEqual(got, []int64{5, 9}) {
		t.Fatalf("kind lookup = %v, want [5 9]", got)
	}
	if got := idx.LookupNormalized("gormlin:9"); !reflect.DeepEqual(got, []int64{5, 9}) {
		t.Fatalf("across-kind lookup = %v, want [5 9]", got)
	}

	got := idx.LookupAnchor(Anchor{Kind: AnchorKindDBID, Normalized: "gormlin:9"})
	got[0] = 99
	if stored := idx.LookupKind(AnchorKindDBID, "gormlin:9"); !reflect.DeepEqual(stored, []int64{5, 9}) {
		t.Fatalf("lookup returned aliased IDs: %v", stored)
	}
}

func TestAnchorIndexRebuildIsDeterministic(t *testing.T) {
	memories := []Memory{
		{ID: 3, Content: "TIX-3"},
		{ID: 1, Content: "gormlin:1"},
		{ID: 2, Content: "refreshLeaseForTenant"},
	}
	one := NewAnchorIndex()
	two := NewAnchorIndex()
	one.Rebuild(memories)
	two.Rebuild([]Memory{memories[1], memories[2], memories[0]})
	if !reflect.DeepEqual(one, two) {
		t.Fatalf("rebuild order changed index:\none=%#v\ntwo=%#v", one, two)
	}
}

func TestAnchorIndexGobRoundTrip(t *testing.T) {
	original := NewAnchorIndex()
	original.Rebuild([]Memory{
		{ID: 1, Content: "gormlin:1 refreshLeaseForTenant"},
		{ID: 2, Content: "TIX-2"},
	})

	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(original); err != nil {
		t.Fatalf("encode: %v", err)
	}
	var loaded AnchorIndex
	if err := gob.NewDecoder(&encoded).Decode(&loaded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !reflect.DeepEqual(original, &loaded) {
		t.Fatalf("round-trip changed index:\noriginal=%#v\nloaded=%#v", original, &loaded)
	}
}
