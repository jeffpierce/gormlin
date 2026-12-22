//go:build !windows

package sandbox

// HoldFolders has nothing to do here: the sandbox itself keeps the folders in
// their place.
func HoldFolders([]string) (func(), error) { return func() {}, nil }
