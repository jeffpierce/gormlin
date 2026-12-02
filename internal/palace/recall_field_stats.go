package palace

// Provenance: ported from the earlier implementation (2026-09-21).
// Recall stage 3 (corpus artifacts).
//
// Adaptation at the type seam: Rebuild over the call's pool only; the
// incremental Set/Update/Delete hooks are dropped, since a projection has no
// mutation path. IDF and average field length are pool-relative, so a
// published per-Generation artifact exists only for the unfiltered active
// corpus and may be reused only when the call's pool is exactly that corpus;
// every narrower pool rebuilds per call. Rebuild's input changes
// from []*Memory to []Memory, the value type a View's EachMemory yields.
// A retained corpus's statistics are carried across Generations by the
// overlay in recall_field_stats_derived.go (gormlin_bugs:580), not by hooks.

import (
	"sort"
	"strings"
	"unicode"
)

const (
	FieldSubject  = "subject"
	FieldKeywords = "keywords"
	FieldTags     = "tags"
	FieldContent  = "content"
)

var fieldStatsFields = [...]string{
	FieldSubject,
	FieldKeywords,
	FieldTags,
	FieldContent,
}

// FieldStats is the lexical-statistics artifact for one recall call's pool.
// A derived one (recall_field_stats_derived.go) leaves the exported fields
// zero and answers through the accessors.
type FieldStats struct {
	TotalDocs   int
	DocumentIDs map[int64]struct{}
	Fields      map[string]*FieldStatsField
	derived     *fieldStatsDerived
}

type FieldStatsField struct {
	TermFrequency     map[string]map[int64]int
	DocumentFrequency map[string]int
	DocumentLengths   map[int64]int
	TotalLength       int
}

func NewFieldStats() *FieldStats {
	s := &FieldStats{
		DocumentIDs: make(map[int64]struct{}),
		Fields:      make(map[string]*FieldStatsField, len(fieldStatsFields)),
	}
	for _, name := range fieldStatsFields {
		s.Fields[name] = newFieldStatsField()
	}
	return s
}

func newFieldStatsField() *FieldStatsField {
	return &FieldStatsField{
		TermFrequency:     make(map[string]map[int64]int),
		DocumentFrequency: make(map[string]int),
		DocumentLengths:   make(map[int64]int),
	}
}

func (s *FieldStats) TotalDocuments() int {
	if s.derived != nil {
		return s.derived.count
	}
	s.ensure()
	return s.TotalDocs
}

func (s *FieldStats) AverageLength(field string) float64 {
	if d, i := s.derivedField(field); d != nil {
		return d.averageLength(i)
	}
	s.ensure()
	f := s.Fields[field]
	if f == nil || s.TotalDocs == 0 {
		return 0
	}
	return float64(f.TotalLength) / float64(s.TotalDocs)
}

func (s *FieldStats) TermFrequency(field string, documentID int64, term string) int {
	if d, i := s.derivedField(field); d != nil {
		return d.termFrequency(i, documentID, strings.ToLower(term))
	}
	s.ensure()
	f := s.Fields[field]
	if f == nil {
		return 0
	}
	return f.TermFrequency[strings.ToLower(term)][documentID]
}

func (s *FieldStats) DocumentFrequency(field, term string) int {
	if d, i := s.derivedField(field); d != nil {
		return d.documentFrequency(i, strings.ToLower(term))
	}
	s.ensure()
	f := s.Fields[field]
	if f == nil {
		return 0
	}
	return f.DocumentFrequency[strings.ToLower(term)]
}

func (s *FieldStats) FieldLength(field string, documentID int64) int {
	if d, i := s.derivedField(field); d != nil {
		return d.fieldLength(i, documentID)
	}
	s.ensure()
	f := s.Fields[field]
	if f == nil {
		return 0
	}
	return f.DocumentLengths[documentID]
}

// Rebuild deterministically reconstructs from a memory pool (stage 2's
// output). It is whole-pool and deterministic: the same pool at the same
// Generation always produces identical stats.
func (s *FieldStats) Rebuild(memories []Memory) {
	*s = *NewFieldStats()
	ordered := make([]Memory, len(memories))
	copy(ordered, memories)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	for i := range ordered {
		s.addMemory(&ordered[i])
	}
}

func (s *FieldStats) addMemory(m *Memory) {
	s.DocumentIDs[m.ID] = struct{}{}
	for _, field := range fieldStatsFields {
		f := s.Fields[field]
		terms := fieldStatsMemoryTokens(m, field)
		f.DocumentLengths[m.ID] = len(terms)
		f.TotalLength += len(terms)

		seen := make(map[string]struct{}, len(terms))
		for _, term := range terms {
			byDocument := f.TermFrequency[term]
			if byDocument == nil {
				byDocument = make(map[int64]int)
				f.TermFrequency[term] = byDocument
			}
			byDocument[m.ID]++
			seen[term] = struct{}{}
		}
		for term := range seen {
			f.DocumentFrequency[term]++
		}
	}
	s.TotalDocs = len(s.DocumentIDs)
}

// ensure fills what an older or hand-built FieldStats lacks. A complete one is
// left untouched, so a built FieldStats that concurrent recalls share through a
// retained corpus is only ever read (gormlin_bugs:570: ensure wrote TotalDocs
// on every read, racing parallel recalls).
func (s *FieldStats) ensure() {
	if s.complete() {
		return
	}
	if s.Fields == nil {
		s.Fields = make(map[string]*FieldStatsField, len(fieldStatsFields))
	}
	for _, name := range fieldStatsFields {
		if s.Fields[name] == nil {
			s.Fields[name] = newFieldStatsField()
			continue
		}
		f := s.Fields[name]
		if f.TermFrequency == nil {
			f.TermFrequency = make(map[string]map[int64]int)
		}
		if f.DocumentFrequency == nil {
			f.DocumentFrequency = make(map[string]int)
		}
		if f.DocumentLengths == nil {
			f.DocumentLengths = make(map[int64]int)
		}
	}
	if s.DocumentIDs == nil {
		s.DocumentIDs = make(map[int64]struct{})
		for _, f := range s.Fields {
			for id := range f.DocumentLengths {
				s.DocumentIDs[id] = struct{}{}
			}
			for _, byDocument := range f.TermFrequency {
				for id := range byDocument {
					s.DocumentIDs[id] = struct{}{}
				}
			}
		}
	}
	s.TotalDocs = len(s.DocumentIDs)
}

func TokenizeFieldStats(text string) []string {
	runes := []rune(strings.ToLower(text))
	tokens := make([]string, 0)
	for i := 0; i < len(runes); {
		if !isFieldStatsAlphaNumeric(runes[i]) {
			i++
			continue
		}

		var span strings.Builder
		fragments := make([]string, 0, 1)
		var fragment strings.Builder
		for i < len(runes) {
			r := runes[i]
			if isFieldStatsAlphaNumeric(r) {
				span.WriteRune(r)
				fragment.WriteRune(r)
				i++
				continue
			}
			if isFieldStatsConnector(r) && fragment.Len() > 0 && i+1 < len(runes) && isFieldStatsAlphaNumeric(runes[i+1]) {
				span.WriteRune(r)
				fragments = append(fragments, fragment.String())
				fragment.Reset()
				i++
				continue
			}
			break
		}
		if fragment.Len() > 0 {
			fragments = append(fragments, fragment.String())
		}
		tokens = append(tokens, fragments...)
		if len(fragments) > 1 {
			tokens = append(tokens, span.String())
		}
	}
	return tokens
}

func isFieldStatsAlphaNumeric(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

func isFieldStatsConnector(r rune) bool {
	return strings.ContainsRune("-:./_", r)
}

func fieldStatsMemoryTokens(m *Memory, field string) []string {
	if m == nil {
		return nil
	}
	var values []string
	switch field {
	case FieldSubject:
		values = []string{m.Subject}
	case FieldKeywords:
		values = m.Keywords
	case FieldTags:
		values = m.Tags
	case FieldContent:
		values = []string{m.Content}
	default:
		return nil
	}
	var tokens []string
	for _, value := range values {
		tokens = append(tokens, TokenizeFieldStats(value)...)
	}
	return tokens
}

func (s *FieldStats) complete() bool {
	if s.derived != nil {
		return true // answered by its accessors; never filled in
	}
	if s.Fields == nil || s.DocumentIDs == nil || s.TotalDocs != len(s.DocumentIDs) {
		return false
	}
	for _, name := range fieldStatsFields {
		f := s.Fields[name]
		if f == nil || f.TermFrequency == nil || f.DocumentFrequency == nil || f.DocumentLengths == nil {
			return false
		}
	}
	return true
}
