package webmcp

import (
	"sort"
	"sync"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// grantKey names one grant: the host-observed origin plus the tool.
type grantKey struct{ origin, tool string }

// grantWatch remembers the effective grant set this service last wrote (or, at
// the first read, found). Anything that later differs was written by something
// other than AnswerConsent or ForgetGrant: a hand edit of settings.json or
// gormlin.json, or a file write by an agent. It stays legitimate but visible.
type grantWatch struct {
	mu         sync.Mutex
	baseline   grantSet
	handEdited map[grantKey]bool
}

// observeGrants compares the effective set just read with the baseline, logs
// each external change and remembers it as hand-edited.
func (s *Service) observeGrants(set grantSet) *seam.WebMCPError {
	w := &s.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.baseline == nil {
		w.baseline, w.handEdited = copyGrants(set), map[grantKey]bool{}
		s.log.Info("webmcp.grant.baseline", "origins", len(set), "tools", countGrants(set))
		return nil
	}
	changes := diffGrants(w.baseline, set)
	if len(changes) == 0 {
		return nil
	}
	defer s.changed()
	overridden, werr := s.overriddenOrigins()
	if werr != nil {
		return werr
	}
	for _, c := range changes {
		layer := "settings.json"
		if overridden[c.key.origin] {
			layer = "gormlin.json"
		}
		decision := string(c.decision)
		if c.removed {
			decision = "removed"
		}
		s.log.Info("webmcp.grant.external_change", "receipt", true, "origin", c.key.origin,
			"tool", c.key.tool, "decision", decision, "layer", layer)
		if c.removed {
			delete(w.handEdited, c.key)
		} else {
			w.handEdited[c.key] = true
		}
	}
	w.baseline = copyGrants(set)
	return nil
}

// rebaseGrants records the effective set after this service's own write of
// own, which is therefore not hand-edited.
func (s *Service) rebaseGrants(own grantKey) {
	set := grantSet{}
	if _, err := s.cfg.Settings.Read(grantsSection, &set); err != nil {
		s.log.Error("webmcp.grants.read_failed", "cause", err.Error())
		return
	}
	w := &s.watch
	w.mu.Lock()
	defer w.mu.Unlock()
	w.baseline = copyGrants(set)
	if w.handEdited == nil {
		w.handEdited = map[grantKey]bool{}
	}
	delete(w.handEdited, own)
}

func (s *Service) grantHandEdited(origin, tool string) bool {
	s.watch.mu.Lock()
	defer s.watch.mu.Unlock()
	return s.watch.handEdited[grantKey{origin, tool}]
}

type grantChange struct {
	key      grantKey
	decision seam.WebMCPGrant // the new decision; empty when removed
	removed  bool
}

func diffGrants(old, cur grantSet) []grantChange {
	var out []grantChange
	for origin, og := range cur {
		for tool, rec := range og.Tools {
			prev, had := old[origin].Tools[tool]
			if !had || prev.Decision != rec.Decision || prev.Digest != rec.Digest {
				out = append(out, grantChange{key: grantKey{origin, tool}, decision: rec.Decision})
			}
		}
	}
	for origin, og := range old {
		for tool := range og.Tools {
			if _, still := cur[origin].Tools[tool]; !still {
				out = append(out, grantChange{key: grantKey{origin, tool}, removed: true})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].key.origin != out[j].key.origin {
			return out[i].key.origin < out[j].key.origin
		}
		return out[i].key.tool < out[j].key.tool
	})
	return out
}

func copyGrants(set grantSet) grantSet {
	out := make(grantSet, len(set))
	for origin, og := range set {
		tools := make(map[string]grantRec, len(og.Tools))
		for name, rec := range og.Tools {
			tools[name] = rec
		}
		out[origin] = originGrants{Tools: tools}
	}
	return out
}

func countGrants(set grantSet) int {
	n := 0
	for _, og := range set {
		n += len(og.Tools)
	}
	return n
}
