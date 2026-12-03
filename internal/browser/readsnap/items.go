package readsnap

import "encoding/json"

// itemSpan is a page of items [start, end). Oversize marks a page holding one
// item larger than the byte budget: it is served alone, never split or dropped.
type itemSpan struct {
	start, end int
	bytes      int
	oversize   bool
}

// itemCost is an item's JSON bytes plus its separator in an array.
func itemCost(it json.RawMessage) int { return len(it) + 1 }

// forwardItems takes items from pos while the page holds fewer than limit items
// and stays within budget bytes; the first item is always taken.
func forwardItems(items []json.RawMessage, pos, limit, budget int) itemSpan {
	if pos > len(items) {
		pos = len(items)
	}
	sp := itemSpan{start: pos, end: pos}
	for sp.end < len(items) && sp.end-sp.start < limit {
		c := itemCost(items[sp.end])
		if sp.end > sp.start && sp.bytes+c > budget {
			break
		}
		sp.bytes += c
		sp.end++
	}
	sp.oversize = sp.end-sp.start == 1 && len(items[sp.start]) > budget
	return sp
}

// backwardItems is forwardItems mirrored: the page ends at end.
func backwardItems(items []json.RawMessage, end, limit, budget int) itemSpan {
	if end > len(items) {
		end = len(items)
	}
	sp := itemSpan{start: end, end: end}
	for sp.start > 0 && sp.end-sp.start < limit {
		c := itemCost(items[sp.start-1])
		if sp.end > sp.start && sp.bytes+c > budget {
			break
		}
		sp.bytes += c
		sp.start--
	}
	sp.oversize = sp.end-sp.start == 1 && len(items[sp.start]) > budget
	return sp
}
