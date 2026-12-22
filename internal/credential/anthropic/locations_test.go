package anthropic

import (
	"path/filepath"
	"slices"
	"testing"
)

// The read boundary takes Claude's sign-in locations from here: the active
// one, CLAUDE_CONFIG_DIR and the default.
func TestCredentialLocationsNamesActiveEnvAndDefault(t *testing.T) {
	base := t.TempDir()
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(base, "env"))
	got := CredentialLocations(filepath.Join(base, "configured.json"))
	for _, want := range []string{
		filepath.Join(base, "configured.json"), filepath.Join(base, "env", ".credentials.json"), filepath.Join(base, "home", ".claude", ".credentials.json"),
	} {
		if !slices.Contains(got, want) {
			t.Fatalf("CredentialLocations=%v lacks %s", got, want)
		}
	}
	if len(CredentialLocations("")) != 2 {
		t.Fatalf("duplicates: %v", CredentialLocations(""))
	}
}
