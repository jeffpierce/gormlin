package providerhost

import "sort"

func (o *nativeResourceOwner) executables() []string {
	if o == nil {
		return nil
	}
	o.mu.RLock()
	bundles := make([]*nativeResourceBundle, 0, len(o.bundles)+1)
	for _, bundle := range o.bundles {
		bundles = append(bundles, bundle)
	}
	if len(bundles) == 0 && o.bundle != nil {
		bundles = append(bundles, o.bundle)
	}
	o.mu.RUnlock()
	seen := map[string]bool{}
	for _, bundle := range bundles {
		if bundle.launcher == nil { // Legacy controlled callers have no process owner.
			seen[bundle.executable] = true
			continue
		}
		current, err := bundle.launcher.Snapshot()
		if err == nil {
			seen[current.Executable()] = true
		}
	}
	out := make([]string, 0, len(seen))
	for path := range seen {
		out = append(out, path)
	}
	sort.Strings(out)
	return out
}
