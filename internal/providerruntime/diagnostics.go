package providerruntime

import "sort"

type ResourceDiagnostic struct {
	RouteInstanceID      string
	Generation           int
	CredentialGeneration int64
	Status               string
	Active               bool
	CandidatePins        int
	LeaseCount           int
	RetirementErrorType  string
}

type Diagnostics struct {
	ActiveRevision uint64
	Held           bool
	Closed         bool
	ActiveBindings int
	CandidateCount int
	ResourceCount  int
	Resources      []ResourceDiagnostic
	Unavailable    []RouteUnavailable
	// Bindings is a value-only copy captured under the registry lock. Callers
	// must project it before crossing another package boundary; it contains no
	// adapter, credential, lease, or process handle.
	Bindings   []BindingSnapshot
	FencedKeys int
}

func (r *Registry) Diagnostics() Diagnostics {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := Diagnostics{
		ActiveRevision: r.activeRevision, Held: r.pending != nil, Closed: r.closed,
		ActiveBindings: len(r.active), CandidateCount: len(r.candidates),
		ResourceCount: len(r.resources), FencedKeys: len(r.routeFences),
		Resources: make([]ResourceDiagnostic, 0, len(r.resources)),
		Bindings:  make([]BindingSnapshot, 0, len(r.active)),
	}
	for _, binding := range r.active {
		out.Bindings = append(out.Bindings, snapshotOf(binding))
	}
	for _, row := range r.activeUnavailable {
		out.Unavailable = append(out.Unavailable, row)
	}
	sort.Slice(out.Unavailable, func(i, j int) bool { return out.Unavailable[i].RouteInstanceID < out.Unavailable[j].RouteInstanceID })
	sort.Slice(out.Bindings, func(i, j int) bool {
		return string(out.Bindings[i].Binding.ModelBindingID) < string(out.Bindings[j].Binding.ModelBindingID)
	})
	for _, state := range r.resources {
		out.Resources = append(out.Resources, ResourceDiagnostic{
			RouteInstanceID: string(state.key.RouteInstanceID), Generation: state.key.Generation,
			CredentialGeneration: state.credentialGeneration,
			Status:               string(state.status), Active: state.active, CandidatePins: state.candidatePins,
			LeaseCount: state.leaseCount, RetirementErrorType: state.retireError,
		})
	}
	sort.Slice(out.Resources, func(i, j int) bool {
		if out.Resources[i].RouteInstanceID != out.Resources[j].RouteInstanceID {
			return out.Resources[i].RouteInstanceID < out.Resources[j].RouteInstanceID
		}
		return out.Resources[i].Generation < out.Resources[j].Generation
	})
	return out
}
