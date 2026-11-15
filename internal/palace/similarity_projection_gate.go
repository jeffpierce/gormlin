package palace

import (
	"context"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One builder per database. A discard invalidates both the active builder and
// views already waiting behind it; waiting never keeps a mutex locked.
type similarityRebuildGate struct {
	done      chan struct{}
	discarded bool
	epoch     *similarityEpoch
	cancel    context.CancelFunc
}

// Non-zero size ensures distinct live epoch objects have distinct identities.
type similarityEpoch struct{ marker byte }

func (p *SimilarityProjection) invalidateSimilarityEpochLocked(database string) {
	if p.epochUsers[database] == 0 {
		delete(p.epochs, database)
		return
	}
	p.epochs[database] = &similarityEpoch{}
}

func (p *SimilarityProjection) enterRebuild(ctx context.Context, database string) (*similarityRebuildGate, func(), error) {
	if len(database) > (ProjectionMaxRetainedBytes-4096)/2 {
		return nil, nil, projectionUnavailable("The similarity gate exceeds the available working memory.", CauseProjectionBoundExceeded)
	}
	releaseMemory, err := tryReserveSimilarityMemory(ctx, int64(4096+2*len(database)))
	if err != nil {
		return nil, nil, err
	}
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		releaseMemory()
		return nil, nil, projectionUnavailable("The Palace similarity projection is closed.", CauseProjectionUnavailable)
	}
	if p.epochs == nil {
		p.epochs = make(map[string]*similarityEpoch)
	}
	if p.epochUsers == nil {
		p.epochUsers = make(map[string]int)
	}
	if p.epochs[database] == nil {
		p.epochs[database] = &similarityEpoch{}
	}
	epoch := p.epochs[database]
	p.epochUsers[database]++
	p.mu.Unlock()
	var releaseOnce sync.Once
	releaseRef := func() {
		releaseOnce.Do(func() {
			p.mu.Lock()
			p.epochUsers[database]--
			if p.epochUsers[database] == 0 {
				delete(p.epochUsers, database)
				delete(p.epochs, database)
				// Rebuild the maps when an identity retires so their retained
				// capacity tracks accounted live callers, not historical peaks.
				if len(p.epochUsers) == 0 {
					p.epochUsers, p.epochs = nil, nil
				} else {
					users := make(map[string]int, len(p.epochUsers))
					epochs := make(map[string]*similarityEpoch, len(p.epochs))
					for key, value := range p.epochUsers {
						users[key] = value
					}
					for key, value := range p.epochs {
						epochs[key] = value
					}
					p.epochUsers, p.epochs = users, epochs
				}
			}
			p.mu.Unlock()
			releaseMemory()
		})
	}
	for {
		if err := ctx.Err(); err != nil {
			releaseRef()
			return nil, nil, err
		}
		p.mu.Lock()
		if p.closed {
			p.mu.Unlock()
			releaseRef()
			return nil, nil, projectionUnavailable("The Palace similarity projection is closed.", CauseProjectionUnavailable)
		}
		if p.epochs[database] != epoch {
			p.mu.Unlock()
			releaseRef()
			return nil, nil, similarityRebuildStale()
		}
		if p.gates == nil {
			p.gates = make(map[string]*similarityRebuildGate)
		}
		if old := p.gates[database]; old != nil {
			p.mu.Unlock()
			select {
			case <-ctx.Done():
				releaseRef()
				return nil, nil, ctx.Err()
			case <-old.done:
			}
			p.mu.Lock()
			discarded := old.discarded
			p.mu.Unlock()
			if discarded {
				releaseRef()
				return nil, nil, similarityRebuildStale()
			}
			continue
		}
		gate := &similarityRebuildGate{done: make(chan struct{}), epoch: epoch}
		p.gates[database] = gate
		p.mu.Unlock()
		return gate, func() {
			p.mu.Lock()
			delete(p.gates, database)
			if len(p.gates) == 0 {
				p.gates = nil
			} else {
				gates := make(map[string]*similarityRebuildGate, len(p.gates))
				for key, value := range p.gates {
					gates[key] = value
				}
				p.gates = gates
			}
			close(gate.done)
			p.mu.Unlock()
			releaseRef()
		}, nil
	}
}

func similarityRebuildStale() error {
	return projectionError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst,
		"The Palace similarity inputs changed while rebuilding. Retry the request.", CauseProjectionStale)
}
