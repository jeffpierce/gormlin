//go:build !windows

package filestore

func replacementSharingProbe(string) (bool, error) { return false, nil }
