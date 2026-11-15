package fs

import (
	"fmt"
	"os"
	"os/exec"
)

// Darwin ACLs are not ordinary xattrs. The platform cp -p implementation
// preserves native ACLs, flags and extended attributes as well as owner/mode.
// Copy into our private sibling stage before writing its replacement bytes.
const metadataCopiesData = true

func preserveMetadata(source, stage string, info os.FileInfo) error {
	if err := exec.Command("/bin/cp", "-p", source, stage).Run(); err != nil {
		return fmt.Errorf("preserve Darwin destination metadata: %w", err)
	}
	return nil
}
