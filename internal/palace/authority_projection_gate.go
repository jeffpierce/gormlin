package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A database holds at most one rebuild; cancelled waiters abandon the gate.
type authorityRebuildGate struct {
	done      chan struct{}
	discarded bool
}

func (p *AuthorityProjection) enterAuthorityRebuild(ctx context.Context, database string) (func(), error) {
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		p.mu.Lock()
		if p.gates == nil {
			p.gates = make(map[string]*authorityRebuildGate)
		}
		if current := p.gates[database]; current != nil {
			done := current.done
			p.mu.Unlock()
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-done:
			}
			p.mu.Lock()
			discarded := current.discarded
			p.mu.Unlock()
			if discarded {
				return nil, authorityRebuildStale()
			}
			continue
		}
		gate := &authorityRebuildGate{done: make(chan struct{})}
		p.gates[database] = gate
		p.mu.Unlock()
		return func() { p.mu.Lock(); delete(p.gates, database); close(gate.done); p.mu.Unlock() }, nil
	}
}

func authorityRebuildStale() error {
	return projectionError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst,
		"The Palace authority projection changed while rebuilding. Retry the request.", CauseProjectionStale)
}

// read serves one database's built state. ok is false when it was never built.
func (p *AuthorityProjection) read(database string) (authorityBuilt, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	built := p.built[database]
	if built == nil {
		return authorityBuilt{state: ProjectionEmpty}, false
	}
	snapshot := *built
	snapshot.claims = authorityCloneEdges(built.claims)
	snapshot.excluded = make(map[int64]struct{}, len(built.excluded))
	for id := range built.excluded {
		snapshot.excluded[id] = struct{}{}
	}
	return snapshot, true
}
