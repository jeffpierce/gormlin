package routing

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// RefError is why a pool reference cannot be used for a send; Cause is the
// typed cause and Message the operator sentence.
type RefError struct{ Cause, Message string }

func (e *RefError) Error() string { return e.Cause + ": " + e.Message }

// Pools is the one route-pool authority: the saved pools (Store), Auto, which
// the host builds from the chosen account route's models with the project lead's tier map
// and the operator's vendor preference, and the
// decision model that picks the level for each message on either.
type Pools struct {
	*Store
	auto            *AutoSource
	decider         Decider
	capture         func(context.Context) (*Pools, error)
	readVendorOrder func(context.Context) (VendorOrder, error)
}

func NewPools(store *Store, auto *AutoSource, decider Decider) *Pools {
	return &Pools{Store: store, auto: auto, decider: decider}
}

// SetStateChangeSink gives the saved pools and the decision model the sink
// their changes are pushed through.
func (p *Pools) SetStateChangeSink(sink seam.StateChangeSink) {
	p.Store.SetStateChangeSink(sink)
	if source, ok := p.decider.(interface{ SetStateChangeSink(seam.StateChangeSink) }); ok {
		source.SetStateChangeSink(sink)
	}
}

// Auto reads Auto for one account route (the Chat menu's Auto row): its
// members, and the decision model's status, both from what the host already
// holds. Auto that cannot decide is shown with the decider's exact reason.
func (p *Pools) Auto(ctx context.Context, choice seam.RouteModelIntent) (AutoView, error) {
	if p.capture != nil {
		bound, err := p.Bind(ctx)
		if err != nil {
			if refusal, ok := err.(*RefError); ok {
				return emptyAuto(refusal.Cause, refusal.Message), nil
			}
			return AutoView{}, err
		}
		return bound.Auto(ctx, choice)
	}
	view := p.auto.Read(ctx, choice)
	view.Decider = p.DeciderStatus(ctx)
	if view.Cause == "" && !view.Decider.Ready {
		view.Cause, view.Unavailable = view.Decider.Cause, view.Decider.Message
	}
	return view, nil
}

// VendorOrder is the effective vendor preference Auto picks by.
func (p *Pools) VendorOrder(ctx context.Context) VendorOrder {
	order, err := p.ReadVendorOrder(ctx)
	if err != nil {
		return VendorOrder{Source: "unreadable"}
	}
	return order
}

// DeciderStatus is the decision model's current status.
func (p *Pools) DeciderStatus(ctx context.Context) DeciderStatus {
	if p.decider == nil {
		return DeciderStatus{Cause: DeciderUnconfigured, Message: "Auto and route pools need the local decision model, and this session has none configured.",
			Model: DecisionModel, Digest: DecisionModelDigest, DownloadBytes: DecisionModelBytes, Processor: ProcessorUnknown}
	}
	return p.decider.Status(ctx)
}

// PullDecisionModel is the operator's Download action for the decision model.
func (p *Pools) PullDecisionModel(ctx context.Context) DeciderStatus {
	if p.decider == nil {
		return p.DeciderStatus(ctx)
	}
	return p.decider.StartPull(ctx)
}

// Decide asks the decision model for one message's level. A failure is a
// *DecideError naming the cause; there is no fallback rule.
func (p *Pools) Decide(ctx context.Context, state DecisionState) (Verdict, error) {
	if p.decider == nil {
		status := p.DeciderStatus(ctx)
		return Verdict{}, &DecideError{Cause: status.Cause, Message: status.Message}
	}
	verdict, err := p.decider.Decide(ctx, state)
	if err != nil {
		// The verdict keeps what the failed decision knew (model, digest, timeout) for the receipt.
		return verdict, decideFailure(err)
	}
	return verdict, nil
}

// Resolve returns the pool a choice names at send: Auto built from its account
// route (waiting for the route's listing when none is held yet), or the saved
// pool by ID. An unusable reference is a *RefError.
func (p *Pools) Resolve(ctx context.Context, choice seam.RouteModelIntent) (Pool, error) {
	return p.resolve(ctx, choice, p.auto.ReadListed)
}

// resolve is Resolve with the Auto read the caller can afford: a send waits for
// the route's listing (ReadListed), a page read answers from what is held (Read).
func (p *Pools) resolve(ctx context.Context, choice seam.RouteModelIntent,
	readAuto func(context.Context, seam.RouteModelIntent) AutoView) (Pool, error) {
	if choice.IsAutoPool() {
		view := readAuto(ctx, choice)
		if len(view.Pool.Members) == 0 || view.Cause != "" {
			return Pool{}, &RefError{Cause: view.Cause, Message: view.Unavailable}
		}
		return view.Pool, nil
	}
	pool, found, err := p.Get(ctx, choice.PoolID)
	switch {
	case err != nil:
		return Pool{}, &RefError{Cause: "route_pool_unreadable", Message: "The route pool could not be read."}
	case !found:
		return Pool{}, &RefError{Cause: "route_pool_missing", Message: "The selected route pool no longer exists. Pick a model or another pool."}
	}
	for i, member := range pool.Members {
		if level := member.LevelOf(); level < 0 || level > MaxLevel {
			return Pool{}, &RefError{Cause: "route_pool_member_level_missing", Message: fmt.Sprintf(
				"Pool %q member %d (model %s) has no level 0-%d. Set its level in Admin > Route pools.", pool.Name, i+1, member.Route.VendorModelID, MaxLevel)}
		}
	}
	return pool, nil
}
