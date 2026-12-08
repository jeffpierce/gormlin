package seam

// ProjectReadBoundary is the host-authorized filesystem snapshot passed to
// native command executors. Neither a provider nor tool arguments can widen it.
type ProjectReadBoundary struct {
	Root   string
	Added  []string
	Denied []ProjectDeniedPath
}

// ProjectDeniedPath pairs one blocked location with a safe diagnostic class.
type ProjectDeniedPath struct {
	Path  string
	Class string
}
