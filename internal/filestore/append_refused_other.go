//go:build !windows

package filestore

// appendRefused is Windows-only: elsewhere an open for append either succeeds or
// fails for a reason waiting cannot fix.
func appendRefused(error) bool { return false }
