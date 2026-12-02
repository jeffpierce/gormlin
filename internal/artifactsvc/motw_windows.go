//go:build windows

package artifactsvc

import (
	"fmt"
	"os"
)

// writeZoneIdentifier writes the Zone.Identifier alternate data stream with
// ZoneId=3 (Internet), the same mark a browser download carries.
func writeZoneIdentifier(path string) error {
	f, err := os.OpenFile(path+":Zone.Identifier", os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return fmt.Errorf("open Zone.Identifier stream: %w", err)
	}
	_, werr := f.WriteString("[ZoneTransfer]\r\nZoneId=3\r\n")
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		return fmt.Errorf("write Zone.Identifier stream: %w", werr)
	}
	return nil
}
