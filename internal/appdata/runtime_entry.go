package appdata

import (
	"fmt"
	"os"

	"github.com/jeffpierce/gormlin/internal/singleinstance"
)

// The legacy root lock is process ownership, not copied profile data. Never
// silently discard a directory or link that merely uses the reserved name.
func runtimeOwnershipEntry(rel string, info os.FileInfo) (bool, error) {
	if rel != singleinstance.LegacyLockFilename {
		return false, nil
	}
	if !info.Mode().IsRegular() {
		return false, fmt.Errorf("appdata: reserved ownership entry %q is not a regular file", rel)
	}
	return true, nil
}
