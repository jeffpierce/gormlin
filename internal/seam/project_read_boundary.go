package seam

// ProjectReadBoundary is the host-authorized filesystem snapshot passed to
// native command executors. Neither a provider nor tool arguments can widen it.
type ProjectReadBoundary struct {
	Root   string
	Added  []string
	Denied []ProjectDeniedPath
	// SharedGit is the git folder the project, a linked worktree, shares with
	// its main repository; empty for any other project. It is one of Added:
	// commands read it and write nothing there.
	SharedGit string
	// SharedGitLink is the same folder as the project's .git file spells it,
	// when that goes through a link.
	SharedGitLink string
}

// ProjectDeniedPath pairs one blocked location with a safe diagnostic class.
type ProjectDeniedPath struct {
	Path  string
	Class string
}
