package palace

// projection_view_set.go — the ViewSet a cross-database projection reads.
//
// Gormlin-native file, written by the Store owner with projection_source.go, which
// is what acquires a set. Nothing here enumerates the catalog: a set holds
// exactly the databases the caller named.

import (
	"slices"
	"sync"
	"time"
)

// storeViewSet is several views acquired in one mutex hold. It asserts only
// that each member's Generation was current at that instant; it is not a
// transaction, and a conclusion drawn from it carries every Generation.
type storeViewSet struct {
	mu       sync.Mutex
	names    []string
	views    map[string]*storeView
	released bool
	// held is how long the acquisition held the Store lock, for receipts.
	held time.Duration
}

var _ ViewSet = (*storeViewSet)(nil)

func (s *storeViewSet) Databases() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.names)
}

func (s *storeViewSet) View(database string) (View, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.released {
		return nil, false
	}
	view, ok := s.views[database]
	if !ok || view == nil {
		return nil, false
	}
	return view, true
}

// Generations reports the set's provenance in the set's own sorted order, so a
// cross-database conclusion records the same list every time it is computed.
func (s *storeViewSet) Generations() []Generation {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Generation, 0, len(s.names))
	for _, name := range s.names {
		if view := s.views[name]; view != nil {
			out = append(out, view.generation)
		}
	}
	return out
}

// Release releases every member and is idempotent.
func (s *storeViewSet) Release() {
	s.mu.Lock()
	views := make([]*storeView, 0, len(s.views))
	for _, view := range s.views {
		if view != nil {
			views = append(views, view)
		}
	}
	s.released = true
	s.mu.Unlock()
	for _, view := range views {
		view.Release()
	}
}
