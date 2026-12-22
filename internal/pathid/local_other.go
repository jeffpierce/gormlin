//go:build !windows

package pathid

// localHops is nil where following a link cannot open a network share on its
// own: the Local functions are the plain calls there.
var localHops *hopOps

// IsNetworkPath is false where a path's spelling cannot name a network share.
func IsNetworkPath(string) bool { return false }
