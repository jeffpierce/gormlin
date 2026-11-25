//go:build !windows

package filestore

// replaceRefused is false where a rename replaces a file regardless of open handles.
func replaceRefused(error) bool { return false }
