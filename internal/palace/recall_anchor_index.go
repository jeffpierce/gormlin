package palace

// Provenance: ported from the earlier implementation (2026-09-21).
// Recall stage 3 (corpus artifacts). Included
// alongside the leaf's named files for the same reason as
// recall_anchor_parser.go: recall_fusion.go, recall_gate.go and
// recall_degraded.go depend on AnchorIndex/AnchorKind and cannot build
// without it.
//
// Adaptation at the type seam: Rebuild over the call's pool only; the
// incremental Set/Update/Delete/removeID hooks are dropped, since a
// projection has no mutation path (per-call rebuild for filtered
// pools; published per-Generation artifacts exist only for the unfiltered
// active corpus). Rebuild's input changes from []*Memory to []Memory, the
// value type a View's EachMemory yields. A retained corpus's index is carried
// across Generations by the overlay in recall_anchor_index_derived.go.

import (
	"sort"
	"strings"
)

// AnchorIndex stores exact-anchor membership for one memory database.
//
// Forward is the per-memory view. Reverse is keyed only by normalized anchor
// so it can answer across-kind queries. ByKind keeps the same membership
// relation partitioned by AnchorKind for callers that need that distinction.
//
// A derived index (recall_anchor_index_derived.go) leaves the exported maps
// nil and answers through the lookups.
type AnchorIndex struct {
	Forward map[int64][]Anchor
	Reverse map[string][]int64
	ByKind  map[AnchorKind]map[string][]int64
	derived *anchorIndexDerived
}

// NewAnchorIndex returns an initialized empty exact-anchor index.
func NewAnchorIndex() *AnchorIndex {
	return &AnchorIndex{
		Forward: make(map[int64][]Anchor),
		Reverse: make(map[string][]int64),
		ByKind:  make(map[AnchorKind]map[string][]int64),
	}
}

// Rebuild deterministically reconstructs the index from a memory pool.
// Memory IDs are unique; sorting also makes the resulting exported slices
// independent of the order in which a caller collected the pool.
func (idx *AnchorIndex) Rebuild(memories []Memory) {
	*idx = *NewAnchorIndex()
	ordered := make([]Memory, len(memories))
	copy(ordered, memories)
	sort.SliceStable(ordered, func(i, j int) bool { return ordered[i].ID < ordered[j].ID })
	for i := range ordered {
		idx.set(&ordered[i])
	}
}

func (idx *AnchorIndex) set(m *Memory) {
	anchors := memoryAnchors(m)
	idx.Forward[m.ID] = anchors
	for _, anchor := range anchors {
		idx.Reverse[anchor.Normalized] = anchorInsertID(idx.Reverse[anchor.Normalized], m.ID)

		byNormalized := idx.ByKind[anchor.Kind]
		if byNormalized == nil {
			byNormalized = make(map[string][]int64)
			idx.ByKind[anchor.Kind] = byNormalized
		}
		byNormalized[anchor.Normalized] = anchorInsertID(byNormalized[anchor.Normalized], m.ID)
	}
}

// Lookup returns the union of exact memberships for the supplied query
// anchors. It is a membership arm only: results are IDs, never scores.
// Duplicate query anchors do not duplicate IDs, and IDs are ascending.
func (idx *AnchorIndex) Lookup(anchors []Anchor) []int64 {
	idx.ensure()
	ids := make(map[int64]struct{})
	for _, anchor := range anchors {
		var matches []int64
		if anchor.Kind == "" {
			matches = idx.LookupNormalized(anchor.Normalized)
		} else {
			matches = idx.LookupAnchor(anchor)
		}
		for _, id := range matches {
			ids[id] = struct{}{}
		}
	}
	return anchorSortedIDs(ids)
}

// LookupAnchor returns memories containing one exact kind-and-normalized
// anchor. An empty kind means across kinds.
func (idx *AnchorIndex) LookupAnchor(anchor Anchor) []int64 {
	if anchor.Kind == "" {
		return idx.LookupNormalized(anchor.Normalized)
	}
	return idx.LookupKind(anchor.Kind, anchor.Normalized)
}

// LookupKind returns memories containing the exact normalized anchor of kind.
func (idx *AnchorIndex) LookupKind(kind AnchorKind, normalized string) []int64 {
	idx.ensure()
	if kind == "" {
		return idx.LookupNormalized(normalized)
	}
	normalized = normalizeAnchorLookup(kind, normalized)
	if idx.derived != nil {
		return anchorCopyIDs(idx.derived.kind(kind, normalized))
	}
	return anchorCopyIDs(idx.ByKind[kind][normalized])
}

// LookupNormalized returns memories containing the normalized anchor across
// all kinds. The returned IDs are sorted and detached from index storage.
func (idx *AnchorIndex) LookupNormalized(normalized string) []int64 {
	if idx.derived != nil {
		return anchorCopyIDs(idx.derived.normalized(normalized))
	}
	idx.ensure()
	return anchorCopyIDs(idx.Reverse[normalized])
}

// LookupText parses a query and returns the union of its exact-anchor hits.
func (idx *AnchorIndex) LookupText(query string) []int64 {
	return idx.Lookup(Parse(query))
}

func (idx *AnchorIndex) ensure() {
	if idx.derived != nil {
		return // answered by its lookups; never filled in
	}
	if idx.Forward == nil {
		idx.Forward = make(map[int64][]Anchor)
	}
	if idx.Reverse == nil {
		idx.Reverse = make(map[string][]int64)
	}
	if idx.ByKind == nil {
		idx.ByKind = make(map[AnchorKind]map[string][]int64)
	}
}

func memoryAnchors(m *Memory) []Anchor {
	if m == nil {
		return nil
	}

	values := make([]string, 0, 2+len(m.Keywords)+len(m.Tags))
	values = append(values, m.Subject, m.Content)
	values = append(values, m.Keywords...)
	values = append(values, m.Tags...)

	anchors := make([]Anchor, 0)
	seen := make(map[anchorIdentity]struct{})
	for _, value := range values {
		for _, anchor := range Parse(value) {
			key := anchorIdentity{Kind: anchor.Kind, Normalized: anchor.Normalized}
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			// Parse slices the memory's text: a kept anchor would keep the
			// whole text of this memory version alive after a derived index
			// replaced it, outside the corpus's counted bytes.
			anchor.Normalized = strings.Clone(anchor.Normalized)
			anchors = append(anchors, anchor)
		}
	}
	return anchors
}

type anchorIdentity struct {
	Kind       AnchorKind
	Normalized string
}

func normalizeAnchorLookup(kind AnchorKind, normalized string) string {
	switch kind {
	case AnchorKindDBID:
		parts := strings.SplitN(normalized, ":", 2)
		if len(parts) == 2 {
			return strings.ToLower(parts[0]) + ":" + parts[1]
		}
	case AnchorKindTicket:
		return strings.ToUpper(normalized)
	case AnchorKindPath:
		return strings.ReplaceAll(normalized, `\`, "/")
	case AnchorKindSHA, AnchorKindVersion:
		return strings.ToLower(normalized)
	}
	return normalized
}

func anchorInsertID(ids []int64, id int64) []int64 {
	position := sort.Search(len(ids), func(i int) bool { return ids[i] >= id })
	if position < len(ids) && ids[position] == id {
		return ids
	}
	ids = append(ids, 0)
	copy(ids[position+1:], ids[position:])
	ids[position] = id
	return ids
}

func anchorCopyIDs(ids []int64) []int64 {
	if len(ids) == 0 {
		return nil
	}
	return append([]int64(nil), ids...)
}

func anchorSortedIDs(ids map[int64]struct{}) []int64 {
	if len(ids) == 0 {
		return nil
	}
	ordered := make([]int64, 0, len(ids))
	for id := range ids {
		ordered = append(ordered, id)
	}
	sort.Slice(ordered, func(i, j int) bool { return ordered[i] < ordered[j] })
	return ordered
}
