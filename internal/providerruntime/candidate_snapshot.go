package providerruntime

import "sort"

// CandidateSnapshot is a value-only view for the trusted activation coordinator.
// It is preparation evidence, not publication, provider readiness, or a lease.
type CandidateSnapshot struct {
	Revision    uint64
	Bindings    []BindingSnapshot
	Routes      []RouteSnapshot
	Unavailable []RouteUnavailable
}

func (c *Candidate) Snapshot() CandidateSnapshot {
	if c == nil {
		return CandidateSnapshot{}
	}
	c.registry.mu.Lock()
	defer c.registry.mu.Unlock()
	out := CandidateSnapshot{Revision: c.revision, Bindings: make([]BindingSnapshot, 0, len(c.bindings))}
	for _, binding := range c.bindings {
		out.Bindings = append(out.Bindings, snapshotOf(binding))
	}
	sort.Slice(out.Bindings, func(i, j int) bool {
		return out.Bindings[i].Binding.ModelBindingID < out.Bindings[j].Binding.ModelBindingID
	})
	for _, state := range c.resources {
		out.Routes = append(out.Routes, routeSnapshotOf(state))
	}
	sort.Slice(out.Routes, func(i, j int) bool {
		if out.Routes[i].Key.RouteInstanceID != out.Routes[j].Key.RouteInstanceID {
			return out.Routes[i].Key.RouteInstanceID < out.Routes[j].Key.RouteInstanceID
		}
		return out.Routes[i].Key.Generation < out.Routes[j].Key.Generation
	})
	for _, row := range c.unavailable {
		out.Unavailable = append(out.Unavailable, row)
	}
	sort.Slice(out.Unavailable, func(i, j int) bool {
		return out.Unavailable[i].RouteInstanceID < out.Unavailable[j].RouteInstanceID
	})
	return out
}
