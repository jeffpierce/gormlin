//go:build !windows

package pathid

// localOps is nil where following a link cannot open a network share on its
// own: ResolveLocal is Resolve there.
var localOps *linkOps

// IsNetworkPath is false where a path's spelling cannot name a network share.
func IsNetworkPath(string) bool { return false }
