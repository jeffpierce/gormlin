// Package toolload owns deferred tool loading for one operation (DESIGN 6.7):
// a small always-loaded core, every other admitted tool deferred until the
// model asks for it through the host's tool_search.
package toolload

import (
	"sort"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Core names the tools that are always loaded when admitted to an operation.
// The actual admitted catalog depends on the operation's role and policy.
var Core = map[string]bool{"fs": true, "palace": true, "exec": true}

// Set is the deferred/loaded state of one operation. It is shared by every
// provider round of that operation and safe for concurrent use.
type Set struct {
	mu       sync.Mutex
	deferred map[string]entry
	loaded   map[string]bool
	eager    []string
}

type entry struct {
	name     string
	describe string
	schema   string
}

// New splits the admitted catalog. It returns nil when nothing would be
// deferred (a role granted only core tools), so such a request carries no
// tool_search and no deferral at all.
func New(all []seam.ToolDefinition) *Set {
	s := &Set{deferred: map[string]entry{}, loaded: map[string]bool{}}
	for _, def := range all {
		if Core[def.Name] {
			s.eager = append(s.eager, def.Name)
			continue
		}
		s.deferred[def.Name] = entry{name: strings.ToLower(def.Name),
			describe: strings.ToLower(def.Description), schema: strings.ToLower(string(def.InputSchema))}
	}
	if len(s.deferred) == 0 {
		return nil
	}
	return s
}

// Deferral is the seam view of the set for one dispatch.
func (s *Set) Deferral() *seam.ToolDeferral {
	deferred := make(map[string]bool, len(s.deferred))
	for name := range s.deferred {
		deferred[name] = true
	}
	return &seam.ToolDeferral{Search: SearchDefinition(s.eager), Deferred: deferred, Loaded: s.LoadedSet}
}

// LoadedSet returns a copy of the loaded names.
func (s *Set) LoadedSet() map[string]bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make(map[string]bool, len(s.loaded))
	for name := range s.loaded {
		out[name] = true
	}
	return out
}

// Loaded returns the loaded names, sorted.
func (s *Set) Loaded() []string {
	set := s.LoadedSet()
	out := make([]string, 0, len(set))
	for name := range set {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// DeferredNames returns every deferred name, sorted.
func (s *Set) DeferredNames() []string {
	out := make([]string, 0, len(s.deferred))
	for name := range s.deferred {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// IsDeferred reports whether name is a deferred tool (loaded or not).
func (s *Set) IsDeferred(name string) bool { _, ok := s.deferred[name]; return ok }

// IsLoaded reports whether name has been loaded in this operation.
func (s *Set) IsLoaded(name string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.loaded[name]
}

func (s *Set) markLoaded(names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, name := range names {
		s.loaded[name] = true
	}
}
