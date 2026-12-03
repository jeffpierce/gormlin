package palace

// recall_anchor_index_derived.go — Gormlin-native. An AnchorIndex derived
// from another one by the memories that changed between two Generations
// (gormlin_bugs:580; recall_field_stats_derived.go is its FieldStats twin).
//
// A derived index leaves its exported maps nil and answers through its
// lookups. Every normalized anchor (and kind) a changed document touched gets
// a whole replacement posting list in the overlay, built as a new slice in
// ascending ID order, exactly the list Rebuild would hold; every other anchor
// answers from the flat base. A changed document's old anchors come from the
// index it is derived from, so removing them parses nothing. Nothing reachable
// from a published index is ever written: lists are copied, never appended to
// in place.

import (
	"maps"
	"sort"
	"unsafe"
)

type anchorIndexDerived struct {
	base *AnchorIndex // flat; never written
	// forward is the anchors of every document changed since base; nil is a
	// document no longer in the pool.
	forward map[int64][]Anchor
	reverse map[string][]int64
	byKind  map[AnchorKind]map[string][]int64
}

// deriveAnchorIndex returns prev with changes applied, or nil when prev is
// neither derived nor a built index. prev is only read.
func deriveAnchorIndex(prev *AnchorIndex, changes []recallDocChange) *AnchorIndex {
	if prev == nil || (prev.derived == nil && (prev.Forward == nil || prev.Reverse == nil || prev.ByKind == nil)) {
		return nil
	}
	d := &anchorIndexDerived{base: prev, forward: map[int64][]Anchor{}, reverse: map[string][]int64{},
		byKind: map[AnchorKind]map[string][]int64{}}
	if p := prev.derived; p != nil {
		d.base, d.forward, d.reverse = p.base, maps.Clone(p.forward), maps.Clone(p.reverse)
		for kind, lists := range p.byKind {
			d.byKind[kind] = maps.Clone(lists)
		}
	}
	for _, c := range changes {
		if c.old != nil {
			for _, anchor := range d.anchorsOf(c.id) {
				d.reverse[anchor.Normalized] = anchorWithoutID(d.normalized(anchor.Normalized), c.id)
				d.kindLists(anchor.Kind)[anchor.Normalized] = anchorWithoutID(d.kind(anchor.Kind, anchor.Normalized), c.id)
			}
		}
		if c.new == nil {
			d.forward[c.id] = nil
			continue
		}
		anchors := memoryAnchors(c.new)
		d.forward[c.id] = anchors
		for _, anchor := range anchors {
			d.reverse[anchor.Normalized] = anchorWithID(d.normalized(anchor.Normalized), c.id)
			d.kindLists(anchor.Kind)[anchor.Normalized] = anchorWithID(d.kind(anchor.Kind, anchor.Normalized), c.id)
		}
	}
	return &AnchorIndex{derived: d}
}

func (d *anchorIndexDerived) anchorsOf(id int64) []Anchor {
	if anchors, ok := d.forward[id]; ok {
		return anchors
	}
	return d.base.Forward[id]
}

func (d *anchorIndexDerived) kindLists(kind AnchorKind) map[string][]int64 {
	lists := d.byKind[kind]
	if lists == nil {
		lists = map[string][]int64{}
		d.byKind[kind] = lists
	}
	return lists
}

func (d *anchorIndexDerived) normalized(normalized string) []int64 {
	if ids, ok := d.reverse[normalized]; ok {
		return ids
	}
	return d.base.Reverse[normalized]
}

func (d *anchorIndexDerived) kind(kind AnchorKind, normalized string) []int64 {
	if ids, ok := d.byKind[kind][normalized]; ok {
		return ids
	}
	return d.base.ByKind[kind][normalized]
}

// anchorWithID is ids (ascending) with id, as a new slice when id is added.
func anchorWithID(ids []int64, id int64) []int64 {
	at := sort.Search(len(ids), func(i int) bool { return ids[i] >= id })
	if at < len(ids) && ids[at] == id {
		return ids
	}
	out := make([]int64, 0, len(ids)+1)
	out = append(append(append(out, ids[:at]...), id), ids[at:]...)
	return out
}

// anchorWithoutID is ids (ascending) without id, as a new slice when id is
// removed.
func anchorWithoutID(ids []int64, id int64) []int64 {
	at := sort.Search(len(ids), func(i int) bool { return ids[i] >= id })
	if at == len(ids) || ids[at] != id {
		return ids
	}
	out := make([]int64, 0, len(ids)-1)
	return append(append(out, ids[:at]...), ids[at+1:]...)
}

// overlayBytes is the heap a derived index owns beyond its shared base: its
// maps, the posting lists, and each overlaid document's anchors with their
// strings (memoryAnchors clones them).
func (idx *AnchorIndex) overlayBytes() int64 {
	if idx == nil || idx.derived == nil {
		return 0
	}
	d := idx.derived
	anchorSize := int64(unsafe.Sizeof(Anchor{}))
	n := goMapBytes(len(d.forward), 8, goSliceHeader) + goIDListMapBytes(d.reverse) + goMapBytes(len(d.byKind), goStringHeader, 8)
	n += goAllocBytes(int64(unsafe.Sizeof(*idx))) + goAllocBytes(int64(unsafe.Sizeof(*d)))
	for _, anchors := range d.forward {
		n += goAllocBytes(int64(cap(anchors)) * anchorSize)
		for _, anchor := range anchors {
			// One under 16 bytes may hold a whole tiny-allocator block alive.
			n += goAllocBytes(max(16, int64(len(anchor.Normalized))))
		}
	}
	for _, lists := range d.byKind {
		n += goIDListMapBytes(lists)
	}
	return n
}
