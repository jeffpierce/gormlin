package ownership

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Ownership principals are the trusted ingresses whose host-stamped surface
// endpoints may own, or intervene in, native Browser input. browser-ownership.v1
// requires Discord's bound path to be an EQUAL principal, so nothing in this
// file branches on the kind name to widen or narrow admission: the same
// accepted-identity, auto-acquire, eligibility, CAS and refusal rules apply to
// every registered surface. The kind name exists so a receipt log line names
// which ingress stamped the endpoint, and so a withdrawal can name the surface
// that went away.
//
// Registration is host Go code only. No bridge or page command reaches it:
// page content and tool arguments can never author ownership identity.
const (
	KindLocalGUI = "local-gui"
	KindDiscord  = "discord"
)

// Principal is one admitted ownership surface. Primary marks the host operator
// endpoint the authority was started with; it cannot be withdrawn while the
// authority lives, because the target belongs to that host.
type Principal struct {
	Kind     string               `json:"kind"`
	Endpoint seam.SurfaceEndpoint `json:"endpoint"`
	Primary  bool                 `json:"primary"`
}

// key is the admission coordinate: accepted principal plus host. Acquisition
// admits by key so one ingress reconnecting under a new endpoint incarnation
// does not strand its own live lease, while Control matches the exact endpoint
// incarnation so a superseded one cannot intervene.
type key struct{ principal, host seam.OpaqueID }

func keyOf(e seam.SurfaceEndpoint) key {
	return key{principal: e.PrincipalID, host: e.HostID}
}

type Registry struct {
	mu      sync.RWMutex
	primary key
	byKey   map[key]Principal
}

func completeEndpoint(e seam.SurfaceEndpoint) bool {
	return e.EndpointID != "" && e.Generation > 0 && e.PrincipalID != "" && e.HostID != ""
}

func newRegistry(e seam.SurfaceEndpoint) (*Registry, error) {
	if !completeEndpoint(e) {
		return nil, fmt.Errorf("browser ownership: incomplete_operator_endpoint")
	}
	r := &Registry{primary: keyOf(e), byKey: map[key]Principal{}}
	r.byKey[r.primary] = Principal{Kind: KindLocalGUI, Endpoint: e, Primary: true}
	return r, nil
}

// Register admits a trusted ingress' endpoint. Re-registering the same endpoint
// is idempotent; a new incarnation of the same surface replaces the old one, so
// the superseded endpoint loses control admission. A second kind claiming an
// already-registered principal/host coordinate is refused rather than
// silently reinterpreted.
func (r *Registry) Register(kind string, e seam.SurfaceEndpoint) (Principal, bool, error) {
	kind = strings.TrimSpace(kind)
	if kind == "" {
		return Principal{}, false, fmt.Errorf("browser ownership: principal_kind_required")
	}
	if !completeEndpoint(e) {
		return Principal{}, false, fmt.Errorf("browser ownership: incomplete_principal_endpoint")
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	k := keyOf(e)
	if existing, ok := r.byKey[k]; ok {
		if existing.Kind != kind {
			return existing, false, fmt.Errorf("browser ownership: principal_kind_conflict")
		}
		if existing.Endpoint == e {
			return existing, false, nil
		}
	}
	p := Principal{Kind: kind, Endpoint: e, Primary: k == r.primary}
	r.byKey[k] = p
	return p, true, nil
}

// Withdraw removes a non-primary surface exactly. A stale incarnation cannot
// withdraw the live one, and an unknown endpoint is not an error: the ingress
// may be closing after the authority already dropped it.
func (r *Registry) Withdraw(e seam.SurfaceEndpoint) (Principal, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	k := keyOf(e)
	existing, ok := r.byKey[k]
	if !ok {
		return Principal{}, false, nil
	}
	if existing.Primary || k == r.primary {
		return existing, false, fmt.Errorf("browser ownership: primary_principal_required")
	}
	if existing.Endpoint != e {
		return existing, false, fmt.Errorf("browser ownership: superseded_principal_endpoint")
	}
	delete(r.byKey, k)
	return existing, true, nil
}

func (r *Registry) admits(k key) (Principal, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.byKey[k]
	return p, ok
}

// Actor admits an accepted operation's identity by its principal/host pair.
func (r *Registry) Actor(v seam.BrowserActor) (Principal, bool) {
	return r.admits(key{principal: v.PrincipalID, host: v.HostID})
}

// Endpoint admits an operator command's exact stamped endpoint incarnation.
func (r *Registry) Endpoint(e seam.SurfaceEndpoint) (Principal, bool) {
	p, ok := r.admits(keyOf(e))
	if !ok || p.Endpoint != e {
		return Principal{}, false
	}
	return p, true
}

// Snapshot lists the admitted surfaces for diagnostics, primary first then by
// kind. Endpoint identities are host-minted opaque IDs; no ingress account,
// user identifier or credential is carried here.
func (r *Registry) Snapshot() []Principal {
	r.mu.RLock()
	out := make([]Principal, 0, len(r.byKey))
	for _, p := range r.byKey {
		out = append(out, p)
	}
	r.mu.RUnlock()
	sort.Slice(out, func(i, j int) bool {
		if out[i].Primary != out[j].Primary {
			return out[i].Primary
		}
		if out[i].Kind != out[j].Kind {
			return out[i].Kind < out[j].Kind
		}
		return out[i].Endpoint.EndpointID < out[j].Endpoint.EndpointID
	})
	return out
}

// RegisterPrincipal admits an additional ownership surface, such as the bound
// Discord ingress once it has opened its own host endpoint. It grants no new
// powers over an existing lease: an operation still acquires only through
// Acquire's accepted identity and auto-acquire rules, and an operator command
// still needs the displayed CAS.
func (a *Authority) RegisterPrincipal(kind string, endpoint seam.SurfaceEndpoint) (Principal, error) {
	p, changed, err := a.principals.Register(kind, endpoint)
	reason := ""
	if err != nil {
		reason = err.Error()
	}
	a.log.Info("browser ownership principal registration", "module", "browser", "receipt", true,
		"requested_kind", kind, "endpoint_id", endpoint.EndpointID, "endpoint_generation", endpoint.Generation,
		"target_id", a.target, "generation", a.generation, "revision", a.Snapshot().Revision,
		"admitted", err == nil, "changed", changed, "reason", reason)
	if err != nil {
		return Principal{}, err
	}
	return p, nil
}

// WithdrawPrincipal drops a surface whose trusted ingress is gone. New
// acquisition and operator commands from it refuse immediately; if it still
// owns input, the watcher releases that lease back to the human with a durable
// owner_surface_withdrawn receipt rather than leaving a phantom agent owner.
func (a *Authority) WithdrawPrincipal(endpoint seam.SurfaceEndpoint) (Principal, error) {
	p, removed, err := a.principals.Withdraw(endpoint)
	reason := ""
	if err != nil {
		reason = err.Error()
	}
	s := a.Snapshot()
	owned := s.State == "agent" && s.Owner != nil && s.Owner.PrincipalID == endpoint.PrincipalID && s.Owner.HostID == endpoint.HostID
	a.log.Info("browser ownership principal withdrawal", "module", "browser", "receipt", true,
		"kind", p.Kind, "endpoint_id", endpoint.EndpointID, "endpoint_generation", endpoint.Generation,
		"target_id", a.target, "generation", a.generation, "revision", s.Revision, "state", s.State,
		"withdrawn", removed, "owned_input", owned, "reason", reason)
	if err != nil {
		return Principal{}, err
	}
	return p, nil
}

// Principals reports the admitted ownership surfaces for the diagnostic lane.
func (a *Authority) Principals() []Principal { return a.principals.Snapshot() }

func (a *Authority) actorPrincipal(v seam.BrowserActor) (Principal, bool) {
	return a.principals.Actor(v)
}

// withdrawn reports an owner (or previous owner) whose surface is no longer
// admitted. A nil actor is not withdrawn; there is nothing to strand.
func (a *Authority) withdrawn(v *seam.BrowserActor) bool {
	if v == nil {
		return false
	}
	_, ok := a.principals.Actor(*v)
	return !ok
}
