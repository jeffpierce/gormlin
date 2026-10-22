package palace

// Provenance: ported from gormlin-app internal/palace/field_stats_test.go at
// commit db473fe6225d9a91db429be4e9971df576db17d7 (2026-09-21). Same header
// as recall_field_stats.go. Adaptation: the incremental-vs-rebuild
// equivalence case is dropped along with Set/Update/Delete; the tokenizer,
// deterministic-rebuild and gob round-trip cases port using []Memory pools.

import (
	"bytes"
	"encoding/gob"
	"reflect"
	"testing"
)

func TestTokenizeFieldStatsPreservesIdentifiersAndFragments(t *testing.T) {
	got := TokenizeFieldStats("gorm-67 db:id gormlin:283 src/pkg/file.go")
	want := []string{
		"gorm", "67", "gorm-67",
		"db", "id", "db:id",
		"gormlin", "283", "gormlin:283",
		"src", "pkg", "file", "go", "src/pkg/file.go",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("tokens = %#v, want %#v", got, want)
	}
}

func TestFieldStatsRebuildFromMapIsDeterministic(t *testing.T) {
	memories := []Memory{
		{ID: 3, Content: "third"},
		{ID: 1, Content: "first"},
		{ID: 2, Content: "second"},
	}
	one := NewFieldStats()
	two := NewFieldStats()
	one.Rebuild(memories)
	two.Rebuild([]Memory{memories[1], memories[2], memories[0]})
	if !reflect.DeepEqual(one, two) {
		t.Fatalf("map rebuild differs from sorted rebuild:\nmap=%#v\nsorted=%#v", one, two)
	}
}

func TestFieldStatsUsesSubjectKeywordsTagsContent(t *testing.T) {
	stats := NewFieldStats()
	stats.Rebuild([]Memory{
		{ID: 1, Subject: "A gorm-67", Keywords: []string{"db:id"}, Tags: []string{"release"}, Content: "alpha alpha"},
		{ID: 2, Tags: []string{"blue"}},
	})
	if got := stats.TotalDocuments(); got != 2 {
		t.Fatalf("total documents = %d, want 2", got)
	}
	if got := stats.TermFrequency(FieldContent, 1, "alpha"); got != 2 {
		t.Errorf("content term frequency = %d, want 2", got)
	}
	if got := stats.DocumentFrequency(FieldTags, "blue"); got != 1 {
		t.Errorf("tags document frequency = %d, want 1", got)
	}
	if got := stats.FieldLength(FieldKeywords, 1); got != 3 {
		t.Errorf("keyword field length = %d, want 3 (db, id, db:id)", got)
	}
}

func TestFieldStatsGobRoundTrip(t *testing.T) {
	original := NewFieldStats()
	original.Rebuild([]Memory{
		{ID: 1, Subject: "A gorm-67", Content: "alpha alpha"},
		{ID: 2, Tags: []string{"blue"}},
	})

	var encoded bytes.Buffer
	if err := gob.NewEncoder(&encoded).Encode(original); err != nil {
		t.Fatalf("encode: %v", err)
	}
	var loaded FieldStats
	if err := gob.NewDecoder(&encoded).Decode(&loaded); err != nil {
		t.Fatalf("decode: %v", err)
	}
	if !reflect.DeepEqual(original, &loaded) {
		t.Fatalf("round-trip changed stats:\noriginal=%#v\nloaded=%#v", original, &loaded)
	}
}
