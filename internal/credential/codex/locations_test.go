package codex

import (
	"path/filepath"
	"slices"
	"testing"
)

// The read boundary takes Codex's sign-in locations from here: the active
// one, CODEX_HOME and the default, so a moved home is still covered.
func TestCredentialLocationsNamesActiveEnvAndDefaultHomes(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	t.Setenv("CODEX_HOME", filepath.Join(base, "env"))
	got := CredentialLocations(filepath.Join(base, "configured"))
	for _, want := range []string{
		filepath.Join(base, "configured", "auth.json"), filepath.Join(base, "env", "auth.json"), filepath.Join(base, "home", ".codex", "auth.json"),
	} {
		if !slices.Contains(got, want) {
			t.Fatalf("CredentialLocations=%v lacks %s", got, want)
		}
	}
	if len(CredentialLocations("")) != 2 {
		t.Fatalf("duplicates: %v", CredentialLocations(""))
	}
}
