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
	mu                 sync.Mutex
	deferred           map[string]entry
	loaded             map[string]bool
	eager              []string
	initiallyLoaded    []string
	initialLoadReasons map[string]string
}

// InitialLoad records a host-selected tool that must be advertised from the
// operation's first provider request, with the reason kept in its receipt.
type InitialLoad struct {
	Name   string
	Reason string
}

type entry struct {
	name     string
	describe string
	schema   string
}

// New splits the admitted catalog. Host-selected initial tools are moved to
// the always-advertised set and retain their reason in the turn receipt. It
// returns nil when nothing would be deferred.
func New(all []seam.ToolDefinition, initial ...InitialLoad) *Set {
	s := &Set{deferred: map[string]entry{}, loaded: map[string]bool{}, initialLoadReasons: map[string]string{}}
	for _, def := range all {
		if reason, ok := initialReason(def.Name, initial); ok {
			s.eager = append(s.eager, def.Name)
			s.initiallyLoaded = append(s.initiallyLoaded, def.Name)
			s.initialLoadReasons[def.Name] = reason
			continue
		}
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
	sort.Strings(s.initiallyLoaded)
	return s
}

func initialReason(name string, initial []InitialLoad) (string, bool) {
	for _, item := range initial {
		if item.Name == name && item.Reason != "" {
			return item.Reason, true
		}
	}
	return "", false
}

// InitiallyLoaded returns a copy of the host-selected initial tools.
func (s *Set) InitiallyLoaded() []string { return append([]string(nil), s.initiallyLoaded...) }

// InitialLoadReasons returns a copy of the reasons for host-selected tools.
func (s *Set) InitialLoadReasons() map[string]string {
	out := make(map[string]string, len(s.initialLoadReasons))
	for name, reason := range s.initialLoadReasons {
		out[name] = reason
	}
	return out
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
