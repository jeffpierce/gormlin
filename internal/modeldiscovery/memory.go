package modeldiscovery

import (
	"encoding/json"
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// memory is the model inventory of this process: the latest attempt and the
// latest success of each exact scope. Model lists are read at boot and by
// explicit refresh; nothing is written to disk and a restart starts empty.
type memory struct {
	mu      sync.Mutex
	seq     int64
	binding map[string]*bindingScope
	route   map[string]*routeScope
	// routeFinish is each route instance's last finished listing, kept only to
	// tell a new listing failure from a repeat of one already warned about.
	routeFinish map[seam.OpaqueID]routeFinishMark
}

type bindingScope struct {
	binding         seam.BindingCoordinate
	seq, successSeq int64
	latest, success *Observation
}

type routeScope struct {
	route           RouteCoordinate
	revision        uint64
	seq, successSeq int64
	listingSeq      int64
	latest, success *RouteObservation
	marks           []RouteObservation // send-derived availability, oldest first
}

// clone deep-copies through JSON so a caller that edits models (effort
// re-resolution, availability marks) never edits the retained inventory.
func clone[T any](v T) T {
	var out T
	encoded, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(encoded, &out)
	}
	if err != nil {
		panic("modeldiscovery: observation cannot be copied: " + err.Error())
	}
	return out
}

func (m *memory) next() int64 { m.seq++; return m.seq }

func (m *memory) bindingScopes() map[string]*bindingScope {
	if m.binding == nil {
		m.binding = map[string]*bindingScope{}
	}
	return m.binding
}

func (m *memory) routeScopes() map[string]*routeScope {
	if m.route == nil {
		m.route = map[string]*routeScope{}
	}
	return m.route
}

// routeMatches lists scopes of one route identity and credential reference at
// or below revision, newest first by the chosen sequence.
func (m *memory) routeMatches(route RouteCoordinate, revision uint64, anyGeneration, bySuccess bool) []*routeScope {
	var out []*routeScope
	for _, sc := range m.routeScopes() {
		r := sc.route
		if r.RouteInstanceID != route.RouteInstanceID || r.AccountID != route.AccountID || r.RouteTypeID != route.RouteTypeID ||
			r.CredentialReference != route.CredentialReference || sc.revision > revision ||
			(!anyGeneration && r.RouteGeneration != route.RouteGeneration) {
			continue
		}
		if bySuccess && sc.success == nil {
			continue
		}
		out = append(out, sc)
	}
	sort.Slice(out, func(i, j int) bool {
		if bySuccess {
			return out[i].successSeq > out[j].successSeq
		}
		return out[i].seq > out[j].seq
	})
	return out
}
