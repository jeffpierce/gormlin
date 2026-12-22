//go:build windows && (ceftrustedinput || cefcallhome || cefsitewitness)

package cef

/*
void shim_allow_windows_standalone_witness(void);
*/
import "C"

// AllowStandaloneWindowsWitness is only built with native test tags. Old
// standalone Go test executables exercise native CEF without bootstrap.exe.
// This route is deliberately not the packaged sandbox capability witness.
func AllowStandaloneWindowsWitness() { C.shim_allow_windows_standalone_witness() }
