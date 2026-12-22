//go:build !linux && !darwin && !windows

package fs

import (
	"fmt"
	"os"
)

const metadataSourceFlags = 0

func copyMetadata(src, dst *os.File) error { return preserveMetadata("", "", nil) }

func preserveMetadata(source, stage string, info os.FileInfo) error {
	return fmt.Errorf("permission-preserving replacement is unavailable on this platform")
}
