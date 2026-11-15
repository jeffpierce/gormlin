//go:build !windows

package fs

func publishReplacement(stage, destination string, existing bool) error {
	return publishFile(stage, destination, existing)
}
