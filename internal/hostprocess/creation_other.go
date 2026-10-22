//go:build !windows && !darwin && !linux

package hostprocess

// Linux's exact /proc creation observer is supplied by its platform leaf.
func CreationToken(int) (string, bool, error) { return "", false, errUnsupported }
