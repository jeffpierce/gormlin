//go:build windows

package defaultbrowser

import (
	"os"
	"testing"
)

// Windows Settings, Open with and the Admin row name a ProgId's application
// through AssocQueryString. A Gormlin registration without the ProgId's
// Application subkey has no name there (HRESULT 0x80070483), so people saw
// the raw ProgId instead of "Gormlin". Registers under a throwaway identity.
func TestRegisteredProgIDHasApplicationName(t *testing.T) {
	t.Setenv(identityEnv, "GormlinTestNaming")
	t.Cleanup(func() {
		if err := Unregister(); err != nil {
			t.Errorf("unregister: %v", err)
		}
	})
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Register(executable, t.TempDir()); err != nil {
		t.Fatal(err)
	}
	name, err := applicationName(progID())
	if err != nil || name != displayName {
		t.Fatalf("Windows names %s %q (err %v); want %q", progID(), name, err, displayName)
	}
}
