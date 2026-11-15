package palace

import (
	"context"
	"unsafe"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The store uses this same charge before allocating its metadata-free copy.
// Fixed charges include slice slots, writer allocations and conservative map
// overhead; string bytes are counted even when immutable storage is shared.
func crosslinkFollowRowBytes(row CrossDBEdge) int64 {
	n := int64(unsafe.Sizeof(row)) + int64(len(row.SourceDB)+len(row.TargetDB)+len(row.RelationType)+len(row.CreatedBy))
	if w := row.AuthoredBy; w != nil {
		n += int64(unsafe.Sizeof(*w)) + int64(len(w.Kind)+len(w.Principal)+len(w.OperationID)+len(w.UsageAttemptID)+len(w.Model)+len(w.Route))
	}
	return n
}

func crosslinkEndpointBytes(key crosslinkEndpointKey, fact crosslinkEndpointFact) int64 {
	return 160 + int64(len(key.database)+len(fact.subject)+len(fact.updatedAt))
}

func crosslinkScopeBytes(scope []string, generations []Generation) int64 {
	n := int64(cap(scope))*int64(unsafe.Sizeof("")) + int64(cap(generations))*int64(unsafe.Sizeof(Generation{}))
	for _, name := range scope {
		n += int64(len(name))
	}
	for _, g := range generations {
		n += int64(len(g.Database) + len(g.Digest))
	}
	return n
}

func crosslinkFollowBoundError() error {
	return projectionError(seam.CodeRouteUnavailable, seam.PhaseValidation, seam.RetryExplicitPolicyOnly,
		"The Palace crosslink projection would exceed its retention bound.", CauseProjectionBoundExceeded)
}

// One global build gate reflects the projection's one set-wide cache and bounds
// its single in-flight row snapshot. Waiting is cancellable, including disjoint
// scopes; it does not hold the state mutex while reading the store.
func (p *crosslinkFollowProjection) enterBuild(ctx context.Context) (func(), uint64, error) {
	p.mu.RLock()
	requestedEpoch := p.epoch
	p.mu.RUnlock()
	for {
		if err := ctx.Err(); err != nil {
			return nil, 0, err
		}
		p.mu.Lock()
		if p.epoch != requestedEpoch {
			p.mu.Unlock()
			return nil, 0, projectionUnavailable("The Palace crosslink projection was discarded while waiting to rebuild.", CauseProjectionUnavailable)
		}
		if p.gate == nil {
			gate := make(chan struct{})
			p.gate = gate
			epoch := p.epoch
			p.mu.Unlock()
			return func() { p.mu.Lock(); p.gate = nil; close(gate); p.mu.Unlock() }, epoch, nil
		}
		gate := p.gate
		p.mu.Unlock()
		select {
		case <-ctx.Done():
			return nil, 0, ctx.Err()
		case <-gate:
		}
	}
}

type crosslinkRetained struct {
	build       crosslinkFollowBuild
	scope       []string
	generations []Generation
}

func (r crosslinkRetained) size() (int, int64) {
	return len(r.build.rows) + len(r.build.endpoints), crosslinkFootprintBytes(r.build.rows, r.build.endpoints) + crosslinkScopeBytes(r.scope, r.generations)
}

// The current state and all replaced states still held by live readers count
// against the same budget before the next in-flight build allocates rows.
func (p *crosslinkFollowProjection) remainingBudget() (int, int64) {
	p.mu.RLock()
	defer p.mu.RUnlock()
	entries, bytes := (crosslinkRetained{p.built, p.scope, p.generations}).size()
	for _, old := range p.retired {
		e, b := old.size()
		entries += e
		bytes += b
	}
	return ProjectionMaxEntries - entries, int64(ProjectionMaxRetainedBytes) - bytes
}

func (p *crosslinkFollowProjection) retireCurrentLocked() {
	if p.state != ProjectionReady || p.leases[p.version] == 0 {
		return
	}
	if p.retired == nil {
		p.retired = make(map[uint64]crosslinkRetained)
	}
	p.retired[p.version] = crosslinkRetained{p.built, p.scope, p.generations}
}

// Production follow calls lease their exact immutable build until the wire page
// has been rendered. Replaced builds are retained and charged until the final
// reader releases them.
func (p *crosslinkFollowProjection) holdCurrent(ctx context.Context, scope []string) (crosslinkRequestView, func(), error) {
	var justBuilt uint64
	for {
		if err := ctx.Err(); err != nil {
			return crosslinkRequestView{}, nil, err
		}
		p.mu.Lock()
		ready := p.state == ProjectionReady && sameScope(p.scope, scope)
		view := crosslinkRequestView{}
		if ready {
			view = crosslinkRequestView{build: p.built, generations: append([]Generation(nil), p.generations...), scope: append([]string(nil), p.scope...), version: p.version}
			if p.leases == nil {
				p.leases = make(map[uint64]int)
			}
			p.leases[view.version]++
		}
		p.mu.Unlock()
		release := func() {
			p.mu.Lock()
			p.leases[view.version]--
			if p.leases[view.version] == 0 {
				delete(p.leases, view.version)
				delete(p.retired, view.version)
			}
			p.mu.Unlock()
		}
		if ready {
			if justBuilt != 0 && view.version == justBuilt {
				return view, release, nil
			}
			fresh, err := p.freshView(ctx, view, scope)
			if err != nil {
				release()
				return crosslinkRequestView{}, nil, err
			}
			if fresh {
				return view, release, nil
			}
			release()
		}
		views, err := p.source.AcquireViews(ctx, scope)
		if err != nil {
			return crosslinkRequestView{}, nil, err
		}
		built, err := p.buildSet(ctx, views)
		views.Release()
		if err != nil {
			return crosslinkRequestView{}, nil, err
		}
		justBuilt = built.version
	}
}
