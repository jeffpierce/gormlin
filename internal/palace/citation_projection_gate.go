package palace

import (
	"context"
	"errors"
)

// A scope acquires all of its databases atomically. Disjoint scopes can build
// concurrently; overlapping scopes wait without holding the projection lock.
type citationRebuildGate struct {
	done      chan struct{}
	discarded bool
}

var citationRebuildRetry = errors.New("citation rebuild inputs changed; retry")

func (p *citationProjection) enterCitationRebuild(ctx context.Context, scope []string) (*citationRebuildGate, func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		p.mu.Lock()
		if p.gates == nil {
			p.gates = make(map[string]*citationRebuildGate)
		}
		var blocker *citationRebuildGate
		for _, db := range scope {
			if p.gates[db] != nil {
				blocker = p.gates[db]
				break
			}
		}
		if blocker != nil {
			p.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-blocker.done:
			}
			continue
		}
		gate := &citationRebuildGate{done: make(chan struct{})}
		for _, db := range scope {
			p.gates[db] = gate
		}
		p.mu.Unlock()
		return gate, func() {
			p.mu.Lock()
			for _, db := range scope {
				if p.gates[db] == gate {
					delete(p.gates, db)
				}
			}
			close(gate.done)
			p.mu.Unlock()
		}, nil
	}
}
