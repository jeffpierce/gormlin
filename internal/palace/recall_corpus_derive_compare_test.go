package palace

// recall_corpus_derive_compare_test.go — the equivalence a derived recall
// corpus owes a full rebuild of the same View (recall_corpus_derive.go):
// the same pool, counts, claims, exclusion and coverage (but its built_at),
// and statistics and anchors that answer every lookup with the same value,
// checked in both directions over every entry either side holds.

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
)

// corpusDiff names the first way got answers differently from want, or "".
func corpusDiff(got, want *recallCorpus) string {
	switch {
	case !reflect.DeepEqual(got.pool, want.pool):
		return fmt.Sprintf("pool: %d members, want %d", len(got.pool), len(want.pool))
	case got.scanned != want.scanned || got.excluded != want.excluded:
		return fmt.Sprintf("scanned/excluded %d/%d, want %d/%d", got.scanned, got.excluded, want.scanned, want.excluded)
	case !reflect.DeepEqual(got.authorityClaims, want.authorityClaims) || !reflect.DeepEqual(got.graphClaims, want.graphClaims):
		return fmt.Sprintf("claims: %d/%d, want %d/%d", len(got.authorityClaims), len(got.graphClaims), len(want.authorityClaims), len(want.graphClaims))
	case len(got.excludedSet) != len(want.excludedSet) || (len(want.excludedSet) > 0 && !reflect.DeepEqual(got.excludedSet, want.excludedSet)):
		return fmt.Sprintf("exclusion: %v, want %v", got.excludedSet, want.excludedSet)
	case coverageImage(got) != coverageImage(want):
		return fmt.Sprintf("coverage:\n got %s\nwant %s", coverageImage(got), coverageImage(want))
	}
	if diff := statsDiff(got.stats, want.stats, want.pool); diff != "" {
		return "stats: " + diff
	}
	return anchorsDiff(got.anchors, want.anchors, want.pool)
}

func coverageImage(c *recallCorpus) string {
	coverage := c.coverage
	if coverage.Projection != nil {
		receipt := *coverage.Projection
		receipt.BuiltAt = ""
		coverage.Projection = &receipt
	}
	raw, _ := json.Marshal(coverage)
	return string(raw)
}

func statsDiff(got, want *FieldStats, pool map[int64]Memory) string {
	if got.TotalDocuments() != want.TotalDocuments() {
		return fmt.Sprintf("documents %d, want %d", got.TotalDocuments(), want.TotalDocuments())
	}
	docs := map[int64]bool{}
	for id := range pool {
		docs[id] = true
	}
	for id := range want.DocumentIDs {
		docs[id] = true
	}
	// Every entry the derived side holds, overlay and base, must be want's.
	type entry struct {
		field, term string
		doc         int64
		n           int
	}
	var held []entry
	dfTerms := map[[2]string]bool{}
	if d := got.derived; d != nil {
		for id, doc := range d.docs {
			docs[id] = true
			for i, field := range fieldStatsFields {
				if doc != nil {
					for term, n := range doc.tf[i] {
						held = append(held, entry{field, term, id, n})
					}
				}
			}
		}
		for i, field := range fieldStatsFields {
			for term := range d.df[i] {
				dfTerms[[2]string{field, term}] = true
			}
			for term, byDoc := range d.fields[i].TermFrequency {
				dfTerms[[2]string{field, term}] = true
				for id, n := range byDoc {
					if _, overlaid := d.docs[id]; !overlaid {
						held = append(held, entry{field, term, id, n})
					}
				}
			}
		}
		for id := range d.base.DocumentIDs {
			docs[id] = true
		}
	}
	for _, field := range fieldStatsFields {
		if got.AverageLength(field) != want.AverageLength(field) {
			return fmt.Sprintf("%s average length %v, want %v", field, got.AverageLength(field), want.AverageLength(field))
		}
		for term, byDoc := range want.Fields[field].TermFrequency {
			dfTerms[[2]string{field, term}] = true
			for id, n := range byDoc {
				held = append(held, entry{field, term, id, -n}) // want's own entries, checked against got
			}
		}
		for id := range docs {
			if got.hasDocument(id) != want.hasDocument(id) || got.FieldLength(field, id) != want.FieldLength(field, id) {
				return fmt.Sprintf("document %d %s: member %v length %d, want %v %d", id, field, got.hasDocument(id),
					got.FieldLength(field, id), want.hasDocument(id), want.FieldLength(field, id))
			}
		}
	}
	for _, e := range held {
		if g, w := got.TermFrequency(e.field, e.doc, e.term), want.TermFrequency(e.field, e.doc, e.term); g != w || (e.n != g && -e.n != w) {
			return fmt.Sprintf("tf(%s, %d, %q) = %d, want %d", e.field, e.doc, e.term, g, w)
		}
	}
	for key := range dfTerms {
		if g, w := got.DocumentFrequency(key[0], key[1]), want.DocumentFrequency(key[0], key[1]); g != w {
			return fmt.Sprintf("df(%s, %q) = %d, want %d", key[0], key[1], g, w)
		}
	}
	return ""
}

// anchorList is one posting list as the index holds it ("" kind = across kinds).
func anchorList(idx *AnchorIndex, kind AnchorKind, normalized string) []int64 {
	switch {
	case idx.derived != nil && kind == "":
		return idx.derived.normalized(normalized)
	case idx.derived != nil:
		return idx.derived.kind(kind, normalized)
	case kind == "":
		return idx.Reverse[normalized]
	}
	return idx.ByKind[kind][normalized]
}

func anchorsDiff(got, want *AnchorIndex, pool map[int64]Memory) string {
	keys := map[AnchorKind]map[string]bool{"": {}}
	add := func(kind AnchorKind, lists map[string][]int64) {
		if keys[kind] == nil {
			keys[kind] = map[string]bool{}
		}
		for normalized := range lists {
			keys[kind][normalized] = true
		}
	}
	for _, idx := range []*AnchorIndex{got, want} {
		if idx.derived != nil {
			add("", idx.derived.reverse)
			for kind, lists := range idx.derived.byKind {
				add(kind, lists)
			}
			idx = idx.derived.base
		}
		add("", idx.Reverse)
		for kind, lists := range idx.ByKind {
			add(kind, lists)
		}
	}
	for kind, normalized := range keys {
		for n := range normalized {
			if g, w := anchorList(got, kind, n), anchorList(want, kind, n); !slices.Equal(g, w) {
				return fmt.Sprintf("anchor %q/%q: %v, want %v", kind, n, g, w)
			}
		}
	}
	for id := range pool {
		forward := got.Forward[id]
		if got.derived != nil {
			forward = got.derived.anchorsOf(id)
		}
		if !reflect.DeepEqual(forward, want.Forward[id]) && (len(forward) > 0 || len(want.Forward[id]) > 0) {
			return fmt.Sprintf("forward anchors of %d: %v, want %v", id, forward, want.Forward[id])
		}
	}
	return ""
}
