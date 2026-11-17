//go:build !windows && !linux && !darwin

package filewatch

import (
	"fmt"
	"runtime"
)

func foldName(name string) string { return name }

// start has no change notification to offer here; the caller compares the
// files on its own schedule instead.
func start(map[string]map[string]bool) (Watcher, error) {
	return nil, fmt.Errorf("filewatch: no change notification on %s", runtime.GOOS)
}
