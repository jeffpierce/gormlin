package palace

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// citationLease charges request-owned working memory until release. All
// fields are protected by p.mu.
type citationLease struct {
	p       *citationProjection
	entries int
	bytes   int
}

func (p *citationProjection) newCitationLease() *citationLease { return &citationLease{p: p} }

func (l *citationLease) reserve(ctx context.Context, entries, bytes int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	l.p.mu.Lock()
	defer l.p.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	if entries < 0 || bytes < 0 || entries > ProjectionMaxEntries-l.p.budgetEntries || bytes > ProjectionMaxRetainedBytes-l.p.budgetBytes {
		return citationBoundExceeded()
	}
	l.entries += entries
	l.bytes += bytes
	l.p.budgetEntries += entries
	l.p.budgetBytes += bytes
	return nil
}

// unreserve releases a temporary parsing allocation after the memory is
// processed; retained allocations remain charged through the lease lifetime.
func (l *citationLease) unreserve(entries, bytes int) {
	l.p.mu.Lock()
	l.entries -= entries
	l.bytes -= bytes
	l.p.budgetEntries -= entries
	l.p.budgetBytes -= bytes
	l.p.mu.Unlock()
}

func (l *citationLease) release() {
	if l == nil {
		return
	}
	l.p.mu.Lock()
	defer l.p.mu.Unlock()
	l.p.budgetEntries -= l.entries
	l.p.budgetBytes -= l.bytes
	l.entries, l.bytes = 0, 0
}

func citationBoundExceeded() error {
	return projectionError(seam.CodeCitationSizeLimit, seam.PhaseValidation, seam.RetryAfterUserAction,
		"The Palace citation query exceeded its computation size limit. Narrow the database scope or split an oversized source.", CauseProjectionBoundExceeded)
}

func (l *citationLease) reserveScaled(ctx context.Context, count, entriesEach, bytesEach int) error {
	if count < 0 || count > ProjectionMaxEntries/entriesEach || count > ProjectionMaxRetainedBytes/bytesEach {
		return citationBoundExceeded()
	}
	return l.reserve(ctx, count*entriesEach, count*bytesEach)
}
