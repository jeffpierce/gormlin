// Package conversationlifecycle provides host-local ordering for owners that
// must make an admission or a destructive conversation operation atomic.
// It has no authority to decide whether an operation is allowed.
package conversationlifecycle

import (
	"context"
	"fmt"
	"sort"
	"sync"
)

type cell struct {
	token chan struct{}
	refs  int
}

// Gate is owned by one host composition. All participants must share that
// instance; separate Gate instances do not coordinate with each other.
type Gate struct {
	mu    sync.Mutex
	cells map[string]*cell
}

// Lease holds every requested conversation in deterministic order. It must be
// released after the owner's local admission or mutation boundary completes.
type Lease struct {
	gate  *Gate
	ids   []string
	cells []*cell
	once  sync.Once
}

// Acquire waits for all named conversations or releases every partial hold on
// cancellation. Gather the full scope before calling; do not nest Acquire or
// expand a held scope, since that would invalidate the global lock ordering.
func (g *Gate) Acquire(ctx context.Context, ids ...string) (*Lease, error) {
	if g == nil || ctx == nil {
		return nil, fmt.Errorf("conversation lifecycle gate or context is unavailable")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	unique := make(map[string]struct{}, len(ids))
	for _, id := range ids {
		if id == "" || len(id) > 512 {
			return nil, fmt.Errorf("conversation lifecycle identity is invalid")
		}
		unique[id] = struct{}{}
	}
	if len(unique) == 0 {
		return nil, fmt.Errorf("conversation lifecycle scope is empty")
	}
	ordered := make([]string, 0, len(unique))
	for id := range unique {
		ordered = append(ordered, id)
	}
	sort.Strings(ordered)
	g.mu.Lock()
	if g.cells == nil {
		g.cells = make(map[string]*cell)
	}
	cells := make([]*cell, len(ordered))
	for i, id := range ordered {
		c := g.cells[id]
		if c == nil {
			c = &cell{token: make(chan struct{}, 1)}
			c.token <- struct{}{}
			g.cells[id] = c
		}
		c.refs++
		cells[i] = c
	}
	g.mu.Unlock()
	acquired := 0
	for _, c := range cells {
		select {
		case <-ctx.Done():
			g.release(ordered, cells, acquired)
			return nil, ctx.Err()
		case <-c.token:
			acquired++
		}
		if err := ctx.Err(); err != nil {
			g.release(ordered, cells, acquired)
			return nil, err
		}
	}
	return &Lease{gate: g, ids: ordered, cells: cells}, nil
}

// Release is safe to call more than once.
func (l *Lease) Release() {
	if l == nil {
		return
	}
	l.once.Do(func() { l.gate.release(l.ids, l.cells, len(l.cells)) })
}

func (g *Gate) release(ids []string, cells []*cell, acquired int) {
	for i := acquired - 1; i >= 0; i-- {
		cells[i].token <- struct{}{}
	}
	g.mu.Lock()
	for i, c := range cells {
		c.refs--
		if c.refs == 0 {
			delete(g.cells, ids[i])
		}
	}
	g.mu.Unlock()
}
