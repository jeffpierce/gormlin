package palace

import (
	"context"
	"errors"
	"strconv"
)

// citationMatcher is a bounded failure-link automaton for one captured catalog.
// Catalog names cannot contain ':', so a name match cannot cross a candidate
// delimiter. The caller retains and accounts for the referenced names.
type citationMatcher struct{ root citationMatcherNode }
type citationMatcherNode struct {
	child, next, fail, queue, trail *citationMatcherNode
	name                            string
	value                           byte
}
type citationReserve func(entries, bytes int) error

type citationTransition struct {
	node  *citationMatcherNode
	value byte
}
type citationBuilder struct {
	ctx     context.Context
	reserve citationReserve
	cache   map[citationTransition]*citationMatcherNode
	root    *citationMatcherNode
	work    int
}

func (b *citationBuilder) step() error {
	b.work++
	if b.work&255 == 0 {
		return b.ctx.Err()
	}
	return nil
}

func citationChild(node *citationMatcherNode, value byte) *citationMatcherNode {
	for child := node.child; child != nil; child = child.next {
		if child.value == value {
			return child
		}
	}
	return nil
}

// transition memoizes construction-time failure walks. Each missing transition
// is reserved once, so building failure links is linear in the trie and its
// fixed byte alphabet rather than repeatedly walking long shared prefixes.
func (b *citationBuilder) transition(node *citationMatcherNode, value byte) (*citationMatcherNode, error) {
	var trail *citationMatcherNode
	var target *citationMatcherNode
	for {
		if err := b.step(); err != nil {
			return nil, err
		}
		if child := citationChild(node, value); child != nil {
			target = child
			break
		}
		if node == b.root {
			target = b.root
			break
		}
		if cached, ok := b.cache[citationTransition{node, value}]; ok {
			target = cached
			break
		}
		node.trail, trail = trail, node
		node = node.fail
	}
	for trail != nil {
		next := trail.trail
		if b.reserve != nil {
			if err := b.reserve(1, 128); err != nil {
				return nil, err
			}
		}
		if b.cache == nil {
			b.cache = make(map[citationTransition]*citationMatcherNode)
		}
		b.cache[citationTransition{trail, value}] = target
		trail.trail = nil
		trail = next
	}
	return target, nil
}

func newCitationMatcher(ctx context.Context, names []string, reserve citationReserve) (*citationMatcher, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if reserve != nil {
		if err := reserve(1, 256); err != nil {
			return nil, err
		}
	}
	m := &citationMatcher{}
	b := citationBuilder{ctx: ctx, reserve: reserve, root: &m.root}
	m.root.fail = &m.root
	for _, name := range names {
		// Store.validName forbids colon even in a legacy catalog. The public
		// ExtractMemoryRefs convenience function still accepts arbitrary maps.
		node := &m.root
		for i := 0; i < len(name); i++ {
			if err := b.step(); err != nil {
				return nil, err
			}
			if name[i] == ':' {
				return nil, errors.New("citation catalog name contains a colon")
			}
			child := citationChild(node, name[i])
			if child == nil {
				if reserve != nil {
					if err := reserve(1, 96); err != nil {
						return nil, err
					}
				}
				child = &citationMatcherNode{value: name[i], next: node.child}
				node.child = child
			}
			node = child
		}
		if name != "" {
			node.name = name
		}
	}
	var first, last *citationMatcherNode
	enqueue := func(node *citationMatcherNode) {
		if last == nil {
			first = node
		} else {
			last.queue = node
		}
		last = node
	}
	for child := m.root.child; child != nil; child = child.next {
		child.fail = &m.root
		enqueue(child)
	}
	for first != nil {
		node := first
		first = node.queue
		if first == nil {
			last = nil
		}
		node.queue = nil
		if err := b.step(); err != nil {
			return nil, err
		}
		for child := node.child; child != nil; child = child.next {
			fail, err := b.transition(node.fail, child.value)
			if err != nil {
				return nil, err
			}
			child.fail = fail
			enqueue(child)
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return m, nil
}

// extract finds candidates at delimiters in one scan. A failure-chain walk at
// a colon is at most the bytes since the previous colon: catalog names cannot
// contain a colon. Those segments are disjoint, so even repeated long shared
// prefixes take linear work in the text plus the vocabulary build.
func (m *citationMatcher) extract(ctx context.Context, text string, reserve citationReserve) ([]MemoryRef, error) {
	var refs []MemoryRef
	var seen map[MemoryRef]struct{}
	root := &m.root
	node := root
	cursor, work := 0, 0
	urls := citationURLTokens{text: text}
	for i := 0; i < len(text); i++ {
		work++
		if work&255 == 0 {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
		}
		if text[i] == ':' {
			end := i + 1
			for end < len(text) && text[end] >= '0' && text[end] <= '9' {
				end++
				work++
				if work&255 == 0 {
					if err := ctx.Err(); err != nil {
						return nil, err
					}
				}
			}
			if end > i+1 && (end == len(text) || !citationWordByte(text[end])) {
				for candidate := node; candidate != root; candidate = candidate.fail {
					work++
					if work&255 == 0 {
						if err := ctx.Err(); err != nil {
							return nil, err
						}
					}
					if candidate.name == "" {
						continue
					}
					start := i - len(candidate.name)
					if start < cursor || start < 0 {
						continue
					}
					prevWord := start > 0 && citationWordByte(text[start-1])
					if prevWord == citationWordByte(text[start]) {
						continue
					}
					// The longest qualifying name has the earliest start.
					// Regex filtering still consumes the selected span.
					cursor = end
					filtered := start > 0 && citationDatabaseNameByte(text[start-1]) || start >= 2 && text[start-2:start] == "//" || urls.inURL(start)
					if !filtered {
						id, err := strconv.ParseInt(text[i+1:end], 10, 64)
						if err == nil {
							ref := MemoryRef{Database: candidate.name, ID: id}
							if _, ok := seen[ref]; !ok {
								if reserve != nil {
									if err := reserve(2, 256); err != nil {
										return nil, err
									}
								}
								if seen == nil {
									seen = make(map[MemoryRef]struct{})
								}
								seen[ref] = struct{}{}
								refs = append(refs, ref)
							}
						}
					}
					break
				}
			}
			node = root
			continue
		}
		child := citationChild(node, text[i])
		for child == nil && node != root {
			node = node.fail
			work++
			if work&255 == 0 {
				if err := ctx.Err(); err != nil {
					return nil, err
				}
			}
			child = citationChild(node, text[i])
		}
		if child != nil {
			node = child
		} else {
			node = root
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return refs, nil
}

func citationWordByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_'
}
