package palace

// recall_field_stats_derived.go — Gormlin-native. A FieldStats derived from
// another one by the memories that changed between two Generations
// (gormlin_bugs:580: the first recall after any write rebuilt the whole
// corpus, ~6.9 s at 30,000 memories).
//
// A derived FieldStats leaves its exported maps nil and answers through its
// accessors: the documents that changed since its flat base (the one Rebuild
// built) are held whole in an overlay, keyed by document; every term those
// documents touched has its new document frequency there; total lengths and
// the document count are carried. Every answer is the integer a Rebuild over
// the same pool would hold, so BM25F scores are bit-identical. Deriving from
// a derived FieldStats copies its overlay and shares its base; nothing
// reachable from a FieldStats is written once it is published (retained
// corpora are read by concurrent recalls, gormlin_bugs:570).

import (
	"maps"
	"unsafe"
)

const fieldStatsFieldCount = len(fieldStatsFields)

// fieldStatsDoc is one overlaid document: term frequencies and length per
// field, in fieldStatsFields order.
type fieldStatsDoc struct {
	tf     [fieldStatsFieldCount]map[string]int
	length [fieldStatsFieldCount]int
}

type fieldStatsDerived struct {
	base   *FieldStats // flat; never written
	fields [fieldStatsFieldCount]*FieldStatsField
	// docs holds every document that differs from base: a nil value is a
	// document base holds that this pool does not.
	docs  map[int64]*fieldStatsDoc
	df    [fieldStatsFieldCount]map[string]int
	total [fieldStatsFieldCount]int
	count int
}

// recallDocChange is one memory whose pool membership or indexed text changed:
// old is its value in the previous pool (nil when it was not in it), new its
// value in this one (nil when it left it).
type recallDocChange struct {
	id       int64
	old, new *Memory
}

// derivedField is s's overlay and field's index, or nil for a flat FieldStats
// or a field it does not know (which a flat one answers with zero too).
func (s *FieldStats) derivedField(field string) (*fieldStatsDerived, int) {
	if s.derived == nil {
		return nil, -1
	}
	if i := fieldStatsIndex(field); i >= 0 {
		return s.derived, i
	}
	return nil, -1
}

func fieldStatsIndex(field string) int {
	for i, name := range fieldStatsFields {
		if name == field {
			return i
		}
	}
	return -1
}

// deriveFieldStats returns prev with changes applied, or nil when prev is
// neither derived nor complete (nothing to derive from). prev is only read.
func deriveFieldStats(prev *FieldStats, changes []recallDocChange) *FieldStats {
	if prev == nil || (prev.derived == nil && !prev.complete()) {
		return nil
	}
	d := &fieldStatsDerived{}
	if p := prev.derived; p != nil {
		*d = fieldStatsDerived{base: p.base, fields: p.fields, docs: maps.Clone(p.docs), total: p.total, count: p.count}
		for i := range d.df {
			d.df[i] = maps.Clone(p.df[i])
		}
	} else {
		d.base, d.count = prev, prev.TotalDocs
		for i, name := range fieldStatsFields {
			d.fields[i] = prev.Fields[name]
			d.total[i] = d.fields[i].TotalLength
		}
	}
	if d.docs == nil {
		d.docs = map[int64]*fieldStatsDoc{}
	}
	for i := range d.df {
		if d.df[i] == nil {
			d.df[i] = map[string]int{}
		}
	}
	for _, c := range changes {
		if c.old != nil {
			d.remove(c.old)
		}
		if c.new != nil {
			d.add(c.id, c.new)
			continue
		}
		if _, inBase := d.base.DocumentIDs[c.id]; inBase {
			d.docs[c.id] = nil
		} else {
			delete(d.docs, c.id)
		}
	}
	return &FieldStats{derived: d}
}

func (d *fieldStatsDerived) remove(m *Memory) {
	for i, name := range fieldStatsFields {
		terms := fieldStatsMemoryTokens(m, name)
		d.total[i] -= len(terms)
		seen := make(map[string]struct{}, len(terms))
		for _, term := range terms {
			if _, dup := seen[term]; dup {
				continue
			}
			seen[term] = struct{}{}
			d.df[i][term] = d.documentFrequency(i, term) - 1
		}
	}
	d.count--
}

func (d *fieldStatsDerived) add(id int64, m *Memory) {
	doc := &fieldStatsDoc{}
	for i, name := range fieldStatsFields {
		terms := fieldStatsMemoryTokens(m, name)
		doc.length[i] = len(terms)
		d.total[i] += len(terms)
		// Grown by insertion to the distinct terms: a hint of len(terms)
		// sized it for every token, 12-34 times its estimate (corpusinc
		// review of 616fe42a8).
		tf := map[string]int{}
		for _, term := range terms {
			tf[term]++
		}
		for term := range tf {
			d.df[i][term] = d.documentFrequency(i, term) + 1
		}
		doc.tf[i] = tf
	}
	d.docs[id] = doc
	d.count++
}

func (d *fieldStatsDerived) documentFrequency(i int, term string) int {
	if n, ok := d.df[i][term]; ok {
		return n
	}
	return d.fields[i].DocumentFrequency[term]
}

func (d *fieldStatsDerived) termFrequency(i int, id int64, term string) int {
	if doc, ok := d.docs[id]; ok {
		if doc == nil {
			return 0
		}
		return doc.tf[i][term]
	}
	return d.fields[i].TermFrequency[term][id]
}

func (d *fieldStatsDerived) fieldLength(i int, id int64) int {
	if doc, ok := d.docs[id]; ok {
		if doc == nil {
			return 0
		}
		return doc.length[i]
	}
	return d.fields[i].DocumentLengths[id]
}

func (d *fieldStatsDerived) averageLength(i int) float64 {
	if d.count == 0 {
		return 0
	}
	return float64(d.total[i]) / float64(d.count)
}

func (d *fieldStatsDerived) has(id int64) bool {
	if doc, ok := d.docs[id]; ok {
		return doc != nil
	}
	_, ok := d.base.DocumentIDs[id]
	return ok
}

// hasDocument reports whether documentID is one of the statistics' documents.
func (s *FieldStats) hasDocument(documentID int64) bool {
	if s.derived != nil {
		return s.derived.has(documentID)
	}
	_, ok := s.DocumentIDs[documentID]
	return ok
}

// overlaid is how many documents a derived FieldStats holds apart from its
// base (0 for a flat one): what the next derivation copies.
func (s *FieldStats) overlaid() int {
	if s == nil || s.derived == nil {
		return 0
	}
	return len(s.derived.docs)
}

// overlayBytes is the heap a derived FieldStats owns beyond its shared base:
// its structs, the document map, each overlaid document's term maps and the
// term strings they keep (every token is its own allocation,
// TokenizeFieldStats), and the document-frequency maps with theirs.
func (s *FieldStats) overlayBytes() int64 {
	if s == nil || s.derived == nil {
		return 0
	}
	d := s.derived
	n := goAllocBytes(int64(unsafe.Sizeof(*s))) + goAllocBytes(int64(unsafe.Sizeof(*d))) + goMapBytes(len(d.docs), 8, 8)
	for _, doc := range d.docs {
		if doc == nil {
			continue
		}
		n += goAllocBytes(int64(unsafe.Sizeof(*doc)))
		for _, tf := range doc.tf {
			n += goMapBytes(len(tf), goStringHeader, 8) + termStringBytes(tf)
		}
	}
	for _, df := range d.df {
		n += goMapBytes(len(df), goStringHeader, 8) + termStringBytes(df)
	}
	return n
}

func termStringBytes(terms map[string]int) int64 {
	var n int64
	for term := range terms {
		n += tokenBytes(len(term))
	}
	return n
}

// tokenBytes is what one kept token string holds: TokenizeFieldStats builds
// it in a strings.Builder (capacity 8, then doubling), and one of up to 16
// bytes shares a 16-byte tiny-allocator block that the kept token keeps alive
// even when its neighbour, a dropped duplicate, is garbage (measured:
// recall_corpus_heap_test.go).
func tokenBytes(n int) int64 {
	size := int64(16)
	for size < int64(n) {
		size *= 2
	}
	return goAllocBytes(size)
}
