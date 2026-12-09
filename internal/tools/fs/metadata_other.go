//go:build !linux && !darwin && !windows

package fs

import (
	"fmt"
	"os"
)

func preserveMetadata(source, stage string, info os.FileInfo) error {
	return fmt.Errorf("permission-preserving replacement is unavailable on this platform")
}
