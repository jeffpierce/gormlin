// Package testwsl verifies prerequisites for native Windows integration tests.
package testwsl

import (
	"strings"
	"unicode/utf16"
)

// noInstalledDistributions accepts the launcher diagnostic, not merely a
// nonzero exit. The stable WSL identifiers also cover localized diagnostics.
func noInstalledDistributions(output string) bool {
	if strings.ContainsRune(output, 0) && len(output)%2 == 0 {
		units := make([]uint16, 0, len(output)/2)
		for i := 0; i < len(output); i += 2 {
			units = append(units, uint16(output[i])|uint16(output[i+1])<<8)
		}
		output = string(utf16.Decode(units))
	}
	return strings.Contains(output, "Windows Subsystem for Linux has no installed distributions") ||
		strings.Contains(output, "WSL_E_DEFAULT_DISTRO_NOT_FOUND") ||
		strings.Contains(output, "WSL_E_DISTRO_NOT_FOUND")
}
