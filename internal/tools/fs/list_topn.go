package fs

import (
	"container/heap"
	"sort"
)

// listedFile is one fs.list result row.
type listedFile struct {
	Path string `json:"path"`
	Size int64  `json:"size"`
	Mod  int64  `json:"mod_time"`
}

// newestFiles keeps the newest `limit` matches while the walk runs, so a
// pattern that matches millions of files never builds a millions-long list
// or stats it after the walk (where Stop could not reach). limit <= 0 keeps
// every match. Order: newest first, then path.
type newestFiles struct {
	limit   int
	matched int
	rows    fileHeap
}

func (n *newestFiles) add(row listedFile) {
	n.matched++
	if n.limit <= 0 || len(n.rows) < n.limit {
		heap.Push(&n.rows, row)
		return
	}
	if older(n.rows[0], row) {
		n.rows[0] = row
		heap.Fix(&n.rows, 0)
	}
}

func (n *newestFiles) sorted() []listedFile {
	out := append([]listedFile(nil), n.rows...)
	sort.Slice(out, func(i, j int) bool { return older(out[j], out[i]) })
	return out
}

func (n *newestFiles) truncated() bool { return n.limit > 0 && n.matched > n.limit }

// older reports whether a ranks after b: an older file, or the same time
// with a later path.
func older(a, b listedFile) bool {
	if a.Mod != b.Mod {
		return a.Mod < b.Mod
	}
	return a.Path > b.Path
}

// fileHeap is a min-heap by rank: the row that would be dropped first is on top.
type fileHeap []listedFile

func (h fileHeap) Len() int           { return len(h) }
func (h fileHeap) Less(i, j int) bool { return older(h[i], h[j]) }
func (h fileHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *fileHeap) Push(x any)        { *h = append(*h, x.(listedFile)) }
func (h *fileHeap) Pop() any {
	old := *h
	last := old[len(old)-1]
	*h = old[:len(old)-1]
	return last
}
