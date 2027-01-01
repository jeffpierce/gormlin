package conversation

import "sort"

func sortedChildOrigins(st *childState) []childOriginRecord {
	out := make([]childOriginRecord, 0, len(st.origins))
	for _, rec := range st.origins {
		out = append(out, rec)
	}
	sort.Slice(out, func(a, b int) bool {
		x, y := out[a].Admission, out[b].Admission
		if !x.CreatedAt.Equal(y.CreatedAt) {
			return x.CreatedAt.Before(y.CreatedAt)
		}
		return x.WorkOriginID < y.WorkOriginID
	})
	return out
}

// allLoadedChildOrigins serves lookups that have no Store in reach.
func allLoadedChildOrigins() []childOriginRecord {
	childStates.mu.Lock()
	type rootedState struct {
		root  string
		state *childState
	}
	states := make([]rootedState, 0, len(childStates.byRoot))
	for root, st := range childStates.byRoot {
		states = append(states, rootedState{root, st})
	}
	childStates.mu.Unlock()
	var out []childOriginRecord
	for _, item := range states {
		item.state.mu.Lock()
		for _, rec := range sortedChildOrigins(item.state) {
			rec.loadedRoot = item.root
			out = append(out, rec)
		}
		item.state.mu.Unlock()
	}
	return out
}
